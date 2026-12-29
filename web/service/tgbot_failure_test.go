package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/mymmrac/telego/telegoapi"
	"github.com/valyala/fasthttp"
)

func TestTelegramFailureReason(t *testing.T) {
	// Mocks only. Every input may contain a private URL or a server description.
	for _, tt := range []struct {
		err  error
		want string
	}{
		{&url.Error{Op: "POST", URL: "private", Err: errors.New("private")}, "network"},
		{fmt.Errorf("private: %w", context.DeadlineExceeded), "timeout"},
		{fmt.Errorf("private: %w", fasthttp.ErrTimeout), "timeout"},
		{fmt.Errorf("private: %w", context.Canceled), "canceled"},
		{fmt.Errorf("private: %w", &telegoapi.Error{Description: "private", ErrorCode: 429}), "API 429"},
		{&telegoapi.Error{Description: "private", ErrorCode: 12345678}, "API"},
		{errors.New("private"), "unknown"},
	} {
		if got := telegramFailureReason(tt.err); got != tt.want {
			t.Errorf("category %q, want %q", got, tt.want)
		}
	}
}
