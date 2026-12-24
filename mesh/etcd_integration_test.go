package mesh

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

// TestEtcdControllerAddRemoveSync drives a real three-member etcd cluster
// through the embedded mesh agents and checks that etcd-sync updates etcd.json
// on every voter after add and remove.
//
//	ETCD_AGENT_URLS="n1=http://10.203.0.1:18080,n2=...,n3=...,n4=..." \
//	ETCD_CA_CERT=ca.crt ETCD_CA_KEY=ca.key go test -run TestEtcdControllerAddRemoveSync ./mesh
func TestEtcdControllerAddRemoveSync(t *testing.T) {
	spec := os.Getenv("ETCD_AGENT_URLS")
	if spec == "" {
		t.Skip("ETCD_AGENT_URLS not set")
	}
	urls := map[string]string{}
	uuidURL := map[string]string{}
	for _, item := range strings.Split(spec, ",") {
		name, url, ok := strings.Cut(item, "=")
		if !ok {
			t.Fatal("bad ETCD_AGENT_URLS item")
		}
		urls[name] = url
		var id int
		if _, e := fmt.Sscanf(name, "n%d", &id); e != nil {
			t.Fatal(e)
		}
		uuidURL[fmt.Sprintf("node-%d", id)] = url
	}
	caPEM, e := os.ReadFile(os.Getenv("ETCD_CA_CERT"))
	if e != nil {
		t.Fatal(e)
	}
	block, _ := pem.Decode(caPEM)
	if block == nil {
		t.Fatal("bad CA PEM")
	}
	caCert, e := x509.ParseCertificate(block.Bytes)
	if e != nil {
		t.Fatal(e)
	}
	keyPEM, e := os.ReadFile(os.Getenv("ETCD_CA_KEY"))
	if e != nil {
		t.Fatal(e)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		t.Fatal("bad CA key PEM")
	}
	var caKey any
	if k, e := x509.ParsePKCS8PrivateKey(keyBlock.Bytes); e == nil {
		caKey = k
	} else if k, e := x509.ParseECPrivateKey(keyBlock.Bytes); e == nil {
		caKey = k
	} else {
		t.Fatal("unsupported CA key")
	}
	c := &Controller{
		ctx:      context.Background(),
		dir:      t.TempDir(),
		enrolled: map[string]Enrolled{},
		ca:       caCert,
		caKey:    caKey,
		caPEM:    caPEM,
	}
	pub := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for _, name := range []string{"n1", "n2", "n3", "n4"} {
		var id int
		fmt.Sscanf(name, "n%d", &id)
		overlay := fmt.Sprintf("10.203.0.%d", id)
		c.enrolled[name] = Enrolled{Node: fmt.Sprintf("node-%d", id), Transport: "embedded", Overlay: overlay, Host: fmt.Sprintf("192.0.2.%d", id), Role: "exit", Pubkey: pub}
		if name != "n4" {
			c.members = append(c.members, Member{Name: name, Host: fmt.Sprintf("192.0.2.%d", id), Overlay: overlay, ClientURL: "https://" + overlay + ":2399", PeerURL: "https://" + overlay + ":2391"})
		}
	}
	client := &http.Client{Timeout: 60 * time.Second}
	c.bridge = func(ctx context.Context, action string, raw json.RawMessage) (any, error) {
		if action != "mesh-agent" {
			return nil, fmt.Errorf("unexpected action %s", action)
		}
		var q struct {
			UUID      string          `json:"uuid"`
			Operation string          `json:"operation"`
			Data      json.RawMessage `json:"data"`
		}
		if e := json.Unmarshal(raw, &q); e != nil {
			return nil, e
		}
		base := uuidURL[q.UUID]
		if base == "" {
			return nil, fmt.Errorf("unknown uuid %s", q.UUID)
		}
		payload, _ := json.Marshal(map[string]any{"operation": q.Operation, "data": q.Data})
		req, e := http.NewRequestWithContext(ctx, "POST", base+"/api/v1/mesh", bytes.NewReader(payload))
		if e != nil {
			return nil, e
		}
		req.Header.Set("Content-Type", "application/json")
		resp, e := client.Do(req)
		if e != nil {
			return nil, errors.New("mesh API unavailable")
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if resp.StatusCode != 200 {
			var failure struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(data, &failure)
			if failure.Error == protocol.ErrUnknownOperation.Error() {
				return nil, protocol.ErrUnknownOperation
			}
			if failure.Error != "" {
				return nil, errors.New(failure.Error)
			}
			return nil, fmt.Errorf("mesh API HTTP %d", resp.StatusCode)
		}
		if !json.Valid(data) {
			return nil, errors.New("invalid mesh API response")
		}
		return json.RawMessage(data), nil
	}
	agentCluster := func(name string) string {
		resp, e := client.Get(urls[name] + "/etcd.json")
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return ""
		}
		var q struct {
			Cluster string `json:"cluster"`
		}
		if e := json.NewDecoder(resp.Body).Decode(&q); e != nil {
			t.Fatal(e)
		}
		return q.Cluster
	}
	members := func() []string {
		ms, e := c.listMembers()
		if e != nil {
			t.Fatal(e)
		}
		names := []string{}
		for _, m := range ms {
			names = append(names, m.Name)
		}
		sort.Strings(names)
		return names
	}
	if got := members(); strings.Join(got, ",") != "n1,n2,n3" {
		t.Fatalf("initial members %v", got)
	}
	// Add a voter: every voter's etcd.json must switch to the four-member cluster.
	if e := c.changeMember("n4", true, nil); e != nil {
		t.Fatal("add n4:", e)
	}
	if got := members(); len(got) != 4 {
		t.Fatalf("members after add %v", got)
	}
	want4 := "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391,n3=https://10.203.0.3:2391,n4=https://10.203.0.4:2391"
	for _, name := range []string{"n1", "n2", "n3", "n4"} {
		if got := agentCluster(name); got != want4 {
			t.Fatalf("%s etcd.json after add: %q", name, got)
		}
	}
	// Remove a voter: remaining voters drop it and n3 stops etcd.
	if e := c.changeMember("n3", false, nil); e != nil {
		t.Fatal("remove n3:", e)
	}
	if got := members(); strings.Join(got, ",") != "n1,n2,n4" {
		t.Fatalf("members after remove %v", got)
	}
	want3 := "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391,n4=https://10.203.0.4:2391"
	for _, name := range []string{"n1", "n2", "n4"} {
		if got := agentCluster(name); got != want3 {
			t.Fatalf("%s etcd.json after remove: %q", name, got)
		}
	}
	if got := agentCluster("n3"); got != "" {
		t.Fatalf("removed n3 kept etcd.json: %q", got)
	}
}
