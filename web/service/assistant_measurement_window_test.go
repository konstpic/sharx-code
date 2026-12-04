package service

import (
	"testing"
	"time"
)

func TestAssistantMeasurementWindow(t *testing.T) {
	for _, tc := range []struct {
		goal     string
		count    int
		interval time.Duration
	}{
		{"сними замер подключения #42 для клиента #4", 8, time.Second},
		{"сделай 8 замеров с интервалом 2 секунды", 8, 2 * time.Second},
		{"5 попыток каждые 0,5 секунды", 5, 500 * time.Millisecond},
		{"take 3 samples every 125 ms", 3, 125 * time.Millisecond},
		{"3 пробы с интервалом 0 с", 3, 0},
		{"один замер подключения #3", 8, time.Second},
		{"30 измерений", 0, 0}, {"-3 пробы", 0, 0}, {"0 проб", 0, 0}, {"10.5 samples", 0, 0},
		{"проверяй в течение 10 минут", 0, 0}, {"с интервалом 3 секунды", 0, 0}, {"каждые две минуты", 0, 0}, {"every 2 minutes", 0, 0},
	} {
		t.Run(tc.goal, func(t *testing.T) {
			n, interval, err := assistantMeasurementWindow(tc.goal)
			if (err != nil) != (tc.count == 0) || n != tc.count || interval != tc.interval {
				t.Fatalf("got count=%d interval=%s err=%v", n, interval, err)
			}
		})
	}
}
