package service

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"net"
	"slices"
	"time"
)

// A single unauthenticated req_pq_multi to DC 2. A matching resPQ is a
// protocol round trip; it does not authenticate Telegram or establish a user session.
// Wire formats: core.telegram.org/mtproto/mtproto-transports and /mtproto/auth_key.
func telemtPQProbe(conn net.Conn, secret []byte, secure bool) bool {
	if len(secret) != 16 {
		return false
	}
	var header [64]byte
	for {
		if _, err := rand.Read(header[:]); err != nil {
			return false
		}
		if header[0] == 0xef || binary.LittleEndian.Uint32(header[4:8]) == 0 {
			continue
		}
		switch string(header[:4]) {
		case "POST", "GET ", "HEAD", "OPTI", "\x16\x03\x01\x02", "\xee\xee\xee\xee", "\xdd\xdd\xdd\xdd":
			continue
		}
		break
	}
	protocol := uint32(0xeeeeeeee)
	if secure {
		protocol = 0xdddddddd
	}
	binary.LittleEndian.PutUint32(header[56:], protocol)
	binary.LittleEndian.PutUint16(header[60:], 2)
	reversed := header
	slices.Reverse(reversed[:])
	stream := func(seed [64]byte) cipher.Stream {
		var material [48]byte
		copy(material[:32], seed[8:40])
		copy(material[32:], secret)
		key := sha256.Sum256(material[:])
		block, _ := aes.NewCipher(key[:])
		return cipher.NewCTR(block, seed[40:56])
	}
	tx, rx := stream(header), stream(reversed)
	encrypted := header
	tx.XORKeyStream(encrypted[:], header[:])
	copy(header[56:], encrypted[56:])
	var packet [44]byte
	le := binary.LittleEndian
	le.PutUint32(packet[:4], 40)
	now := time.Now()
	le.PutUint64(packet[12:], uint64(now.Unix())<<32|(uint64(now.Nanosecond())<<32/1_000_000_000)&^3)
	le.PutUint32(packet[20:], 20)
	le.PutUint32(packet[24:], 0xbe7e8ef1)
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return false
	}
	copy(packet[28:], nonce[:])
	tx.XORKeyStream(packet[:], packet[:])
	if _, err := conn.Write(append(header[:], packet[:]...)); err != nil {
		return false
	}
	reader := cipher.StreamReader{S: rx, R: conn}
	var length [4]byte
	if _, e := io.ReadFull(reader, length[:]); e != nil {
		return false
	}
	n := le.Uint32(length[:])
	if n < 64 || n > 4096 {
		return false
	}
	response := make([]byte, n)
	if _, e := io.ReadFull(reader, response); e != nil {
		return false
	}
	return telemtValidPQ(response, nonce)
}

func telemtValidPQ(frame []byte, nonce [16]byte) bool {
	if len(frame) < 65 {
		return false
	}
	le := binary.LittleEndian
	n := int(le.Uint32(frame[16:]))
	if n < 45 || n > len(frame)-20 || len(frame)-20-n > 15 || le.Uint64(frame[:8]) != 0 || le.Uint32(frame[20:]) != 0x05162463 || !bytes.Equal(frame[24:40], nonce[:]) {
		return false
	}
	// Check the TL byte string and fingerprint vector within the declared message.
	body := frame[20 : 20+n]
	pqLen := int(body[36])
	if pqLen == 0 || pqLen > 8 {
		return false
	}
	vector := 36 + (1+pqLen+3)&^3
	if vector+8 > len(body) || le.Uint32(body[vector:]) != 0x1cb5c415 {
		return false
	}
	count := le.Uint32(body[vector+4:])
	return count > 0 && count <= 32 && len(body) == vector+8+int(count)*8
}
