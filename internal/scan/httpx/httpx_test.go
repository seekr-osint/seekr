package httpx

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
)

func TestExplain(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&StatusError{Code: 429, URL: "https://grep.app/api/search?q=x"}, "grep.app is rate limiting"},
		{&StatusError{Code: 403, URL: "https://example.com/a"}, "example.com refused"},
		{fmt.Errorf("get: %w", &net.DNSError{Name: "psbdmp.ws", Err: "no such host"}), "psbdmp.ws could not be found"},
		{context.DeadlineExceeded, "did not answer in time"},
	}
	for _, c := range cases {
		if got := Explain(c.err); !strings.Contains(got, c.want) {
			t.Errorf("Explain(%v) = %q, want it to contain %q", c.err, got, c.want)
		}
	}
}
