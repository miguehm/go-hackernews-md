package auth

import (
	"net/netip"
	"testing"
	"time"
)

func TestLimiterAllowsBurstAndRefills(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	clock := newFakeClock(now)
	limiter := newLimiter(2, 2, clock.Now)

	if ok, _ := limiter.Allow("ip:1"); !ok {
		t.Fatal("first attempt denied")
	}
	if ok, _ := limiter.Allow("ip:1"); !ok {
		t.Fatal("second attempt denied")
	}
	ok, retry := limiter.Allow("ip:1")
	if ok {
		t.Fatal("third attempt allowed")
	}
	if retry <= 0 {
		t.Fatalf("retry after = %s", retry)
	}
	if ok, _ := limiter.Allow("ip:2"); !ok {
		t.Fatal("different key denied")
	}

	clock.Advance(30 * time.Second)
	if ok, _ := limiter.Allow("ip:1"); !ok {
		t.Fatal("attempt after refill denied")
	}
}

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	tests := []struct {
		name      string
		remote    string
		forwarded string
		trusted   []netip.Prefix
		want      string
	}{
		{"direct", "203.0.113.9:1234", "", nil, "203.0.113.9"},
		{"ignores xff from untrusted peer", "203.0.113.9:1234", "198.51.100.7", trusted, "203.0.113.9"},
		{"trusted peer uses xff", "10.0.0.5:1234", "198.51.100.7, 10.0.0.5", trusted, "198.51.100.7"},
		{"skips trusted hops", "10.0.0.5:1234", "198.51.100.7, 10.0.0.6", trusted, "198.51.100.7"},
		{"only trusted hops", "10.0.0.5:1234", "10.0.0.6, 10.0.0.7", trusted, "10.0.0.5"},
		{"malformed xff", "10.0.0.5:1234", "not-an-ip", trusted, "10.0.0.5"},
		{"ipv6", "[2001:db8::1]:1234", "", nil, "2001:db8::1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClientIP(tc.remote, tc.forwarded, tc.trusted); got != tc.want {
				t.Fatalf("ClientIP() = %q, want %q", got, tc.want)
			}
		})
	}
}
