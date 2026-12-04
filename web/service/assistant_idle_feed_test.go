package service

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestIdleFeedUsesDeliveredRouteAndPinsSubscription(t *testing.T) {
	const base = "vless://test-uuid@worker.example:44975?type=tcp&encryption=none&security=reality&sni=front.example&pbk=example&sid=1&fp=chrome&spx=%2Fone#Name"
	resolve := func(t *testing.T, body, feed string) *idleFeedRoute {
		t.Helper()
		route, e := selectIdleFeedRoute(base64.StdEncoding.EncodeToString([]byte(body)), "test-uuid", "worker.example", 44975, feed)
		if e != nil {
			t.Fatal(e)
		}
		return route
	}
	r := resolve(t, base, "one")
	if r.outbound["settings"].(map[string]any)["address"] != "worker.example" {
		t.Fatal("did not use the published address")
	}
	if resolve(t, strings.Replace(base, "%2Fone", "%2Ftwo", 1), "one").digest != r.digest {
		t.Fatal("random spider path changed subscription identity")
	}
	if resolve(t, base, "two").digest == r.digest || resolve(t, strings.Replace(base, "pbk=example", "pbk=changed", 1), "one").digest == r.digest {
		t.Fatal("subscription or transport change was ignored")
	}
	for _, in := range []string{base + "\n" + base, strings.Replace(base, "test-uuid", "other", 1), strings.Replace(base, "44975", "44976", 1), strings.Replace(base, "type=tcp", "type=ws", 1), strings.Replace(base, "type=tcp", "type=tcp&type=raw", 1), strings.Replace(base, "type=tcp", "type=tcp&host=other", 1), "not a subscription"} {
		if _, e := selectIdleFeedRoute(in, "test-uuid", "worker.example", 44975, "one"); e == nil {
			t.Fatal("unsupported or ambiguous route accepted")
		}
	}
}
