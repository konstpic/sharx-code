package rollout

import "testing"

func TestCanonicalUpgrade(t *testing.T) {
	for _, tag := range []string{"2.17.10", "2.18.0", "2.18.01", "2.19", "2.19.0-rc", "v2.19.0", "2.19.1\n", "latest", "2.19.0@sha256:abc", "registry/repo:2.19.0", "3.0.0 --help"} {
		if (Request{JobID: "123456abcdef", Target: tag, Action: "check"}).Valid() {
			t.Errorf("accepted %q", tag)
		}
	}
	if !Upgrade("2.18.9", "2.18.10") || !Upgrade("2.18.0", "3.0.0") || Upgrade("2.18.1", "2.18.0") || Upgrade("latest", "2.18.1") {
		t.Fatal("incorrect stable version ordering")
	}
}
