package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/finn-freitag/cellularbox/internal/config"
)

func TestSafeAttachmentContentType(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		inline bool
	}{
		{"image/png", "image/png", true},
		{"IMAGE/JPEG", "image/jpeg", true},
		{"image/svg+xml", "application/octet-stream", false},
		{"text/html", "application/octet-stream", false},
		{"text/html; charset=utf-8", "application/octet-stream", false},
		{"application/xhtml+xml", "application/octet-stream", false},
		{"text/plain", "text/plain; charset=utf-8", true},
		{"", "application/octet-stream", false},
		{"garbage;;;", "application/octet-stream", false},
	}
	for _, c := range cases {
		got, inline := safeAttachmentContentType(c.in)
		if got != c.want || inline != c.inline {
			t.Errorf("safeAttachmentContentType(%q) = %q,%v want %q,%v", c.in, got, inline, c.want, c.inline)
		}
	}
}

func TestClientIPUsesRightmostForwardedFor(t *testing.T) {
	s := &Server{cfg: config.Config{TrustProxyHeader: true}}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	r.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.9")
	if ip := s.clientIP(r); ip != "203.0.113.9" {
		t.Fatalf("clientIP = %q, want right-most proxy-observed address", ip)
	}
	r.Header.Set("X-Forwarded-For", "not-an-ip")
	if ip := s.clientIP(r); ip != "127.0.0.1" {
		t.Fatalf("clientIP = %q, want fallback to RemoteAddr", ip)
	}
}

func TestValidUSSDCode(t *testing.T) {
	for _, ok := range []string{"*100#", "#100#", "*101*1#", "*#06#"} {
		if !validUSSDCode(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "1", "+4915112345", "*100#;x", "tel:*100#", "*100# ", "12345"} {
		if validUSSDCode(bad) {
			t.Errorf("%q should be rejected", bad)
		}
	}
}
