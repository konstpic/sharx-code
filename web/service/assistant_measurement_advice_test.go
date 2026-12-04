package service

import (
	"strings"
	"testing"
)

func TestMeasurementFlagsSuccessfulLatencyOutlier(t *testing.T) {
	for _, tc := range []struct {
		n           int
		median, max float64
		spike       bool
	}{
		{8, 140, 1300, true}, {8, 5, 50, false}, {8, 500, 700, false}, {2, 140, 1300, false},
	} {
		got := strings.Join(measurementAdvice(measurementStats{attempts: tc.n, success: tc.n, median: tc.median, max: tc.max}, "en"), " ")
		if strings.Contains(got, "latency spike") != tc.spike {
			t.Fatalf("%+v: %s", tc, got)
		}
	}
}
