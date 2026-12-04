package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/xtls/xray-core/infra/conf"
)

func xhttpTestRoute(query url.Values) (*idleFeedRoute, error) {
	const id = "f97e7c8b-b68a-4aa7-9014-b6de83a3120d"
	link := url.URL{Scheme: "vless", User: url.User(id), Host: "example.invalid:443", RawQuery: query.Encode(), Fragment: "QA"}
	return selectIdleFeedRoute(link.String(), id, "example.invalid", 443, "fixture-subscription")
}

func TestXHTTPFeedWorkerRouteUsesSubscription(t *testing.T) {
	const ex = `{"sessionIDPlacement":"query","sessionIDKey":"qaSession","seqPlacement":"query","seqKey":"qaSeq","xPaddingBytes":"64-128","uplinkHTTPMethod":"GET","uplinkDataPlacement":"header","scMaxEachPostBytes":"128-512","xmux":{"maxConnections":"1-2"}}`
	q := url.Values{"type": {"xhttp"}, "security": {"tls"}, "sni": {"server.invalid"}, "fp": {"chrome"}, "alpn": {"h2,http/1.1"}, "pcs": {strings.Repeat("00", 32)}, "path": {"/uplink?q=a+b"}, "host": {"gateway.invalid"}, "mode": {"packet-up"}, "extra": {ex}, "x_padding_bytes": {"64-128"}}
	r, err := xhttpTestRoute(q)
	if err != nil {
		t.Fatal(err)
	}
	ib := &model.Inbound{Protocol: model.VLESS, StreamSettings: `{"network":"xhttp","security":"tls"}`}
	cl := &model.ClientEntity{UUID: "f97e7c8b-b68a-4aa7-9014-b6de83a3120d"}
	ob, err := probeOutboundForRoute(ib, cl, "unpublished.invalid", r)
	if err != nil {
		t.Fatal(err)
	}
	stream := ob["streamSettings"].(map[string]any)
	if stream["network"] != "xhttp" || stream["security"] != "tls" || stream["sockopt"] != nil || ob["settings"].(map[string]any)["address"] != "example.invalid" {
		t.Fatal("test client did not retain subscription transport/address")
	}
	tls := stream["tlsSettings"].(map[string]any)
	if tls["serverName"] != "server.invalid" || tls["fingerprint"] != "chrome" || tls["pinnedPeerCertSha256"] != q.Get("pcs") || strings.Join(tls["alpn"].([]string), ",") != q.Get("alpn") {
		t.Fatal("TLS options were changed")
	}
	var actual conf.SplitHTTPConfig
	if err := json.Unmarshal(stream["xhttpSettings"].(json.RawMessage), &actual); err != nil {
		t.Fatal(err)
	}
	if actual.Path != q.Get("path") || actual.Host != q.Get("host") || actual.Mode != "packet-up" || actual.SessionIDKey != "qaSession" || actual.SeqKey != "qaSeq" || actual.UplinkHTTPMethod != "GET" || actual.UplinkDataPlacement != "header" || actual.XPaddingBytes.To != 128 || actual.ScMaxEachPostBytes.To != 512 || actual.Xmux.MaxConnections.To != 2 {
		t.Fatal("link options were lost")
	}
	if _, err := transferVariantRoute(r, transferProbeMSS); err == nil {
		t.Fatal("XHTTP must not receive a RAW MSS variant")
	}
	if _, err := probeOutboundForRoute(ib, cl, "example.invalid", nil); err == nil {
		t.Fatal("no feed must not silently use RAW")
	}
	for _, extra := range []string{`"downloadSettings":{"address":"separate.example"}`, `"headers":{"X-Individual":"required"}`, `"extra":{"sessionIDLength":14}`} {
		ib.StreamSettings = `{"network":"xhttp","xhttpSettings":{` + extra + `}}`
		if _, err := probeOutboundForRoute(ib, cl, "example.invalid", r); !errors.Is(err, errXHTTPFeedUnsupported) {
			t.Fatal("silently tested an incomplete ordinary subscription")
		}
	}
	ib.StreamSettings = `{"network":"xhttp","security":"tls"}`
	cl.UUID = "changed"
	if _, err := probeOutboundForRoute(ib, cl, "example.invalid", r); err == nil {
		t.Fatal("changed client credentials accepted")
	}
	cl.UUID = "f97e7c8b-b68a-4aa7-9014-b6de83a3120d"
	ib.StreamSettings = `{"network":"tcp"}`
	if _, err := probeOutboundForRoute(ib, cl, "example.invalid", r); err == nil {
		t.Fatal("changed inbound transport accepted")
	}
	q.Set("path", "/changed")
	current, err := xhttpTestRoute(q)
	if err != nil || current.digest == r.digest {
		t.Fatal("subscription path change did not invalidate identity")
	}
}

func TestXHTTPFeedDeclinesUnsupportedWithoutDowngrade(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"extra", `{"downloadSettings":{"address":"unregistered.invalid"}}`},
		{"extra", `{"sockopt":{"dialerProxy":"freedom"}}`},
		{"extra", `{"xPaddingBytes":2147483647}`},
		{"extra", `{"xmux":{"maxConnections":1000}}`},
		{"extra", `{"xmux":{"unsupported":1}}`},
		{"extra", `{"uplinkDataPlacement":"header"}`},
		{"extra", "null"}, {"extra", "{"}, {"allowInsecure", "1"}, {"pcs", "invalid-hash"}, {"flow", "xtls-rprx-vision"}, {"mode", "alien"}, {"security", "opaque"}, {"headerType", "http"}, {"path", "/a\nb"},
	} {
		q := url.Values{"type": {"xhttp"}, "mode": {"stream-up"}, "security": {"tls"}}
		q.Set(tc.key, tc.value)
		if _, err := xhttpTestRoute(q); !errors.Is(err, errXHTTPFeedUnsupported) {
			t.Errorf("accepted unsupported %s or returned wrong error", tc.key)
		}
	}
	for _, q := range []url.Values{
		{"type": {"xhttp"}, "mode": {"auto", "packet-up"}},
		{"type": {"xhttp"}, "extra": {`{"xPaddingBytes":"64-128"}`}, "x_padding_bytes": {"64-256"}},
		{"type": {"xhttp"}, "security": {"none"}, "sni": {"unused.invalid"}},
		{"type": {"xhttp"}, "security": {"reality"}, "fp": {"chrome"}},
	} {
		if _, err := xhttpTestRoute(q); !errors.Is(err, errXHTTPFeedUnsupported) {
			t.Error("ambiguous or incomplete XHTTP link accepted")
		}
	}
	for _, mode := range []string{"", "auto", "packet-up", "stream-up", "stream-one"} {
		for _, network := range []string{"xhttp", "splithttp"} {
			q := url.Values{"type": {network}, "mode": {mode}, "security": {"none"}}
			if _, err := xhttpTestRoute(q); err != nil {
				t.Errorf("valid %s %s: %v", network, mode, err)
			}
		}
	}
}

func TestXHTTPFeedStandalonePinsPublishedHost(t *testing.T) {
	db := testdb.New(t)
	save := func(obj any) {
		t.Helper()
		if err := db.Create(obj).Error; err != nil {
			t.Fatal(err)
		}
	}
	ib := model.Inbound{UserId: 7, Protocol: model.VLESS, Enable: true, Port: 44976, Tag: "qa-xhttp", Settings: `{"encryption":"none"}`, StreamSettings: `{"network":"xhttp","security":"none"}`}
	cl := model.ClientEntity{UserId: 7, Name: "qa", Enable: true, UUID: "f97e7c8b-b68a-4aa7-9014-b6de83a3120d", SubID: "fixture"}
	save(&ib)
	save(&cl)
	save(&model.ClientInboundMapping{ClientId: cl.Id, InboundId: ib.Id})
	step := AssistantStep{InboundID: ib.Id, ClientID: cl.Id}
	testHost := model.Host{UserId: 7, Name: "QA publication", Kind: model.HostKindAddress, Address: "assigned.test", Port: 8453, Enable: true}
	save(&testHost)
	save(&model.HostInboundMapping{HostId: testHost.Id, InboundId: ib.Id})
	var target atomic.Value
	target.Store("assigned.test:8453")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sub/fixture" {
			t.Error("unexpected subscription path")
		}
		fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte("vless://"+cl.UUID+"@"+target.Load().(string)+"?type=xhttp&path=%2Fqa&mode=packet-up&security=none")))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	t.Setenv("XUI_SUB_PORT", u.Port())
	t.Setenv("XUI_SUB_PATH", "/sub/")
	t.Setenv("XUI_SUB_DOMAIN", "feed.test")
	t.Setenv("XUI_SUB_CERT_FILE", "")
	settings := &SettingService{}
	if err := settings.setBool("subEnable", true); err != nil {
		t.Fatal(err)
	}
	if err := settings.setBool("multiNodeMode", false); err != nil {
		t.Fatal(err)
	}
	read := func(owner int) bool {
		r, e := readTransferFeed(context.Background(), owner, step)
		return e == nil && r.network() == "xhttp"
	}
	if !read(7) {
		t.Fatal("did not accept standalone XHTTP from the registered host at its published port")
	}
	if read(8) {
		t.Fatal("another tenant's publication accepted")
	}
	if _, e := readIdleFeed(context.Background(), 7, step); e == nil {
		t.Fatal("standalone XHTTP enabled a worker-only idle probe")
	}
	target.Store("unregistered.test:8453")
	if read(7) {
		t.Fatal("unregistered feed endpoint accepted")
	}
	target.Store("assigned.test:8454")
	if read(7) {
		t.Fatal("unregistered feed port accepted")
	}
	if err := db.Model(&testHost).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	target.Store("assigned.test:8453")
	if read(7) {
		t.Fatal("disabled host accepted")
	}
	target.Store("feed.test:44976")
	if !read(7) {
		t.Fatal("configured standalone publication with the inbound port rejected")
	}
	t.Setenv("XUI_SUB_DOMAIN", "")
	if read(7) {
		t.Fatal("guessed a publication on a wildcard listener")
	}
	t.Setenv("XUI_SUB_DOMAIN", "feed.test")
	if err := settings.setBool("multiNodeMode", true); err != nil {
		t.Fatal(err)
	}
	if read(7) {
		t.Fatal("standalone subscription used after switching to multi-node mode")
	}
}
