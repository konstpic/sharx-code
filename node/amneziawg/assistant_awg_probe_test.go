package amneziawg

import "testing"

func TestAWGProbeRequiresUniquePeerHostPrefix(t *testing.T) {
	for _, tc := range []struct{ s, want string }{
		{"other 10.1.1.4/32\nselected 10.1.1.3/32", "10.1.1.3"},
		{"selected 0.0.0.0/0", ""}, {"selected 10.1.1.3/32, 10.1.1.4/32", ""},
		{"selected 10.1.1.3/32\nselected 10.1.1.7/32", ""}, {"selected 127.0.0.1/32", ""},
	} {
		a := awgProbePeerAddress(tc.s, "selected")
		if tc.want == "" && a.IsValid() || tc.want != "" && a.String() != tc.want {
			t.Fatal(a, tc.s)
		}
	}
}
