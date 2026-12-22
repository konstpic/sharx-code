package sub

import (
	"encoding/json"
	"testing"
)

func TestApplyXhttpPaddingParamsCarriesUplinkMethod(t *testing.T) {
	xh := map[string]any{
		"uplinkHTTPMethod": "GET", "xPaddingBytes": "100-1000", "xPaddingObfsMode": true,
		"xPaddingKey": "_dc", "xPaddingHeader": "X-Cache", "xPaddingPlacement": "queryInHeader", "xPaddingMethod": "tokenish",
		"sessionPlacement": "header", "uplinkChunkSize": float64(4096),
	}
	params := map[string]string{}
	applyXhttpPaddingParams(xh, params)
	var extra map[string]any
	if err := json.Unmarshal([]byte(params["extra"]), &extra); err != nil {
		t.Fatalf("extra: %v (%q)", err, params["extra"])
	}
	for k, want := range map[string]any{"uplinkHTTPMethod": "GET", "xPaddingHeader": "X-Cache", "xPaddingMethod": "tokenish", "sessionIDPlacement": "header", "uplinkChunkSize": float64(4096)} {
		if extra[k] != want {
			t.Errorf("extra[%s] = %v, want %v", k, extra[k], want)
		}
	}
}

func TestApplyXhttpPaddingParamsUnchangedWithoutNewFields(t *testing.T) {
	params := map[string]string{}
	applyXhttpPaddingParams(map[string]any{"xPaddingBytes": "100-1000", "uplinkHTTPMethod": "", "uplinkChunkSize": float64(0)}, params)
	if params["extra"] != `{"xPaddingBytes":"100-1000"}` {
		t.Errorf("extra = %q", params["extra"])
	}
}

func TestApplyXhttpPaddingParamsCarriesXmuxAndMinInterval(t *testing.T) {
	xh := map[string]any{
		"scMinPostsIntervalMs": "10-50", "serverMaxHeaderBytes": float64(16384),
		"xmux": map[string]any{"maxConcurrency": "16-32", "hKeepAlivePeriod": float64(30)},
	}
	params := map[string]string{}
	applyXhttpPaddingParams(xh, params)
	var extra map[string]any
	if err := json.Unmarshal([]byte(params["extra"]), &extra); err != nil {
		t.Fatalf("extra: %v", err)
	}
	if extra["scMinPostsIntervalMs"] != "10-50" {
		t.Errorf("scMinPostsIntervalMs = %v", extra["scMinPostsIntervalMs"])
	}
	if _, leaked := extra["serverMaxHeaderBytes"]; leaked {
		t.Error("serverMaxHeaderBytes is server-only and must not reach client links")
	}
	xm, _ := extra["xmux"].(map[string]any)
	if xm["maxConcurrency"] != "16-32" || xm["hKeepAlivePeriod"] != float64(30) {
		t.Errorf("xmux = %v", xm)
	}
}

func TestApplyXhttpPaddingParamsCarriesPacketLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  any
	}{
		{"fixed", "8192", "8192"},
		{"range", "4096-8192", "4096-8192"},
		{"number", float64(8192), float64(8192)},
		{"unset", "", nil},
		{"zero", float64(0), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]string{}
			applyXhttpPaddingParams(map[string]any{
				"uplinkDataPlacement": "header", "uplinkChunkSize": float64(4096),
				"scMaxEachPostBytes": tc.value,
			}, params)
			var extra map[string]any
			if err := json.Unmarshal([]byte(params["extra"]), &extra); err != nil {
				t.Fatal(err)
			}
			if got := extra["scMaxEachPostBytes"]; got != tc.want {
				t.Fatalf("client packet limit = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestXHTTPHeaderSharing(t *testing.T) {
	xh := map[string]any{"headers": map[string]any{"X-Demo": "a%20b & c", "Host": "example.org", "cookie": "cookie", "Authorization": "token", "bad key": "bad", "X-Broken": "x\r\ny", "content-length": "123"}}
	params := map[string]string{}
	applyXhttpPaddingParams(xh, params)
	if len(params) != 0 {
		t.Fatal("headers appeared in existing links")
	}
	xh["shareHeaders"] = true
	applyXhttpPaddingParams(xh, params)
	var extra struct{ Headers map[string]string }
	if err := json.Unmarshal([]byte(params["extra"]), &extra); err != nil || len(extra.Headers) != 1 || extra.Headers["X-Demo"] != "a%20b & c" {
		t.Fatal("incorrect XHTTP headers", err)
	}
	vm := map[string]any{}
	applyXhttpPaddingToVmessObj(xh, vm)
	if headers, ok := vm["headers"].(map[string]string); !ok || len(headers) != 1 || headers["X-Demo"] != "a%20b & c" {
		t.Fatal("missing VMess headers")
	}
	svc := SubJsonService{}
	st := svc.streamData(`{"network":"xhttp","xhttpSettings":{"headers":{"X-Demo":"ok"},"shareHeaders":true}}`)
	settings := st["xhttpSettings"].(map[string]any)
	if settings["shareHeaders"] != nil || settings["headers"] == nil {
		t.Fatal("JSON subscription contains panel flag or lost its headers")
	}
}
