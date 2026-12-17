package middleware

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestLoginPeerCanonicalization(t *testing.T) {
	for _, pair := range [][2]string{
		{"192.0.2.1:1", "192.0.2.1:65535"},
		{"192.0.2.1:1234", "[::ffff:192.0.2.1]:80"},
		{"[2001:db8::1]:1234", "[2001:0db8:0:0:0:0:0:1]:80"},
	} {
		first, ok1 := loginPeerKey(pair[0])
		second, ok2 := loginPeerKey(pair[1])
		if !ok1 || !ok2 || first != second {
			t.Errorf("equivalent peers have different budgets: %v", pair)
		}
	}
	for _, remote := range []string{"", "192.0.2.1", "client.example:80", "not-an-ip:80"} {
		if _, ok := loginPeerKey(remote); ok {
			t.Errorf("accepted invalid peer %q", remote)
		}
	}
	first, _ := loginPeerKey("192.0.2.1:80")
	second, _ := loginPeerKey("192.0.2.2:80")
	if first == second {
		t.Fatal("different IPs share a budget")
	}
}

func TestLoginSourceRequiresTrustedSingleHeader(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/auth/login", nil)
	trusted := []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	req.RemoteAddr = "[::ffff:192.0.2.1]:8123"
	for _, values := range [][]string{nil, {""}, {"192.0.2.5", "192.0.2.6"}, {"192.0.2.5, 192.0.2.6"}, {"host"}, {"::"}, {"ff02::1"}, {"fe80::1%en0"}, {"192.0.2.3:443"}} {
		req.Header["X-Forwarded-For"] = values
		if _, ok := loginSource(req, trusted); ok {
			t.Fatal("accepted ambiguous source", values)
		}
	}
	req.Header.Set("X-Forwarded-For", "::ffff:203.0.113.10")
	if source, ok := loginSource(req, trusted); !ok || source != "203.0.113.10:0" {
		t.Fatal("mapped source not normalized")
	}
	req.RemoteAddr = "192.0.2.5:1234"
	if source, ok := loginSource(req, trusted); !ok || source != req.RemoteAddr {
		t.Fatal("arbitrary header was trusted")
	}
}
