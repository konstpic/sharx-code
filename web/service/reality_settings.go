package service

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
)

func newX25519Keys() (private, public string, err error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	b64 := base64.RawURLEncoding
	return b64.EncodeToString(key.Bytes()), b64.EncodeToString(key.PublicKey().Bytes()), nil
}

// newRealitySettings is the panel representation: client-only values stay in
// the nested settings block until subscription generation.
func newRealitySettings(sni string) (map[string]any, error) {
	private, public, err := newX25519Keys()
	if err != nil {
		return nil, err
	}
	shortIDs := make([]string, 4)
	for i := range shortIDs {
		var id [4]byte
		if _, err := rand.Read(id[:]); err != nil {
			return nil, err
		}
		shortIDs[i] = hex.EncodeToString(id[:])
	}
	return map[string]any{
		"show": false, "xver": 0, "target": sni + ":443", "serverNames": []string{sni},
		"privateKey": private, "shortIds": shortIDs,
		"settings": map[string]string{"publicKey": public, "fingerprint": "chrome", "serverName": sni, "spiderX": "/"},
	}, nil
}
