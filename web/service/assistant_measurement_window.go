package service

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	measurementCount        = regexp.MustCompile(`(?i)(?:^|[^#№\pL\d.,-])(-?\d+(?:[.,]\d+)?)\s*(?:замер[а-я]*|измерени[а-я]*|проб(?:а|ы)?|попыт[а-я]*|раз(?:а)?|samples?|probes?|attempts?|times)(?:$|[^\pL\d])`)
	measurementPause        = regexp.MustCompile(`(?i)(?:интервал(?:ом)?|кажды[ейх]|через каждые|every|interval(?: of)?)\s*[:=]?\s*(?:в\s+)?(-?\d+(?:[.,]\d+)?)\s*(\pL+)`)
	measurementPauseKeyword = regexp.MustCompile(`(?i)(?:интервал(?:ом)?|кажды[ейх]|every|interval)(?:$|[^\pL])`)
	measurementDuration     = regexp.MustCompile(`(?i)(?:в течение|на протяжении|длительностью|during|for|на)\s+\d+(?:[.,]\d+)?\s*(?:мс|сек|мин|час|ms|seconds?|minutes?|hours?)`)
)

func assistantMeasurementWindow(goal string) (int, time.Duration, error) {
	const defaultCount = 8
	count, interval := defaultCount, time.Second
	invalid := errors.New("invalid measurement window")
	if measurementDuration.MatchString(goal) {
		return 0, 0, invalid
	}
	counts := measurementCount.FindAllStringSubmatch(goal, -1)
	if len(counts) > 1 {
		return 0, 0, invalid
	}
	if len(counts) == 1 {
		n, err := strconv.Atoi(counts[0][1])
		if err != nil || n < 2 || n > defaultCount {
			return 0, 0, invalid
		}
		count = n
	}
	pauses := measurementPause.FindAllStringSubmatch(goal, -1)
	if len(pauses) > 1 || len(pauses) == 0 && measurementPauseKeyword.MatchString(goal) {
		return 0, 0, invalid
	}
	if len(pauses) == 1 {
		unit := "s"
		switch strings.ToLower(pauses[0][2]) {
		case "миллисекунда", "миллисекунд", "миллисекунды", "мс", "ms", "millisecond", "milliseconds":
			unit = "ms"
		case "секунд", "секунда", "секунды", "секунду", "сек", "с", "s", "sec", "secs", "second", "seconds":
		default:
			return 0, 0, invalid
		}
		pause, err := time.ParseDuration(strings.ReplaceAll(pauses[0][1], ",", ".") + unit)
		if err != nil || pause < 0 || pause > 2*time.Second || pause%time.Millisecond != 0 {
			return 0, 0, invalid
		}
		interval = pause
	}
	return count, interval, nil
}
