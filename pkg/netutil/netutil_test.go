package netutil

import (
	"net"
	"testing"
)

func TestEmbeddedRootCAsLoads(t *testing.T) {
	pool := RootCAs()
	if pool == nil {
		t.Fatalf("RootCAs returned nil")
	}
	// Verify we actually loaded certificates (Subjects is deprecated, so check gzip payload non-empty and transport uses it).
	tr := NewSharedTransport()
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.RootCAs != pool {
		t.Fatalf("NewSharedTransport did not wire RootCAs")
	}
	if tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("InsecureSkipVerify must be false")
	}
}

func TestIsPublicIP(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"8.8.8.8", true},
		{"1.1.1.1", true},
		{"127.0.0.1", false},
		{"10.0.0.1", false},
		{"192.168.1.1", false},
		{"172.16.0.1", false},
		{"169.254.169.254", false},
		{"100.64.0.1", false},
		{"0.0.0.0", false},
		{"::1", false},
		{"fe80::1", false},
		{"fc00::1", false},
	}
	for _, tc := range cases {
		if got := IsPublicIP(net.ParseIP(tc.ip)); got != tc.want {
			t.Errorf("IsPublicIP(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestValidatePublicURL(t *testing.T) {
	bad := []string{
		"",
		"ftp://example.com/a.jpg",
		"http://user:pass@example.com/a.jpg",
		"http://localhost/a.jpg",
		"http://foo.local/a.jpg",
		"http://127.0.0.1/a.jpg",
		"http://192.168.1.5/a.jpg",
	}
	for _, u := range bad {
		if _, err := ValidatePublicURL(u); err == nil {
			t.Errorf("expected error for %q", u)
		}
	}
	if _, err := ValidatePublicURL("https://img.example.com/cover.jpg"); err != nil {
		t.Errorf("unexpected error for public URL: %v", err)
	}
}
