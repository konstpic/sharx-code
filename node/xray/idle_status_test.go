package xray

import (
	core "github.com/konstpic/sharx-code/v2/xray"
	"testing"
)

func TestExplicitLevelZeroConnIdle(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		want  int
		known bool
	}{
		{`{"levels":{"0":{"connIdle":3},"1":{"connIdle":19}}}`, 3, true},
		{`{"levels":{"0":{"connIdle":0}}}`, 0, true},
		{`{"levels":{"1":{"connIdle":19}}}`, 0, false},
		{`{"levels":{"0":{"connIdle":null}}}`, 0, false},
		{`{"levels":{"0":{"connIdle":"3"}}}`, 0, false},
		{`{"levels":{"0":{"connIdle":-1}}}`, 0, false},
		{`{}`, 0, false},
	} {
		got, known := levelZeroConnIdleSeconds(&core.Config{Policy: []byte(tc.raw)})
		if got != tc.want || known != tc.known {
			t.Fatal(got, known, tc)
		}
	}
	m := &Manager{config: &core.Config{Policy: []byte(`{"levels":{"0":{"connIdle":9}}}`)}}
	if _, ok := m.GetStatus()["xrayLevelZeroConnIdleSeconds"]; ok {
		t.Fatal("stopped worker exposed saved policy as running")
	}
}
