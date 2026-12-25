package screensaver

import (
	"net"
	"testing"
)

func TestPickBestIPv4(t *testing.T) {
	tests := []struct {
		name  string
		cands []ifaceAddr
		want  string
	}{
		{
			name: "skips usb0 gadget and picks wlan0",
			cands: []ifaceAddr{
				{name: "usb0", ip: net.ParseIP("192.168.15.244")},
				{name: "wlan0", ip: net.ParseIP("192.168.1.42")},
			},
			want: "192.168.1.42",
		},
		{
			name: "ignores loopback link-local and ipv6",
			cands: []ifaceAddr{
				{name: "wlan0", ip: net.ParseIP("fe80::1")},
				{name: "wlan0", ip: net.ParseIP("127.0.0.1")},
				{name: "wlan0", ip: net.ParseIP("169.254.10.2")},
				{name: "en0", ip: net.ParseIP("10.0.0.8")},
			},
			want: "10.0.0.8",
		},
		{
			name: "prefers preferred wifi prefix over fallback eth0",
			cands: []ifaceAddr{
				{name: "eth0", ip: net.ParseIP("172.16.0.5")},
				{name: "wlp2s0", ip: net.ParseIP("192.168.3.9")},
			},
			want: "192.168.3.9",
		},
		{
			name: "falls back to non-usb interface if no wlan or en",
			cands: []ifaceAddr{
				{name: "USB1", ip: net.ParseIP("192.168.15.200")},
				{name: "br0", ip: net.ParseIP("192.168.50.10")},
			},
			want: "192.168.50.10",
		},
		{
			name: "returns empty when only usb0 is present",
			cands: []ifaceAddr{
				{name: "usb0", ip: net.ParseIP("192.168.15.244")},
			},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := pickBestIPv4(tc.cands); got != tc.want {
				t.Fatalf("pickBestIPv4() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFirewallPortBoundsGuard(t *testing.T) {
	if OpenFirewallPort("test", 0) {
		t.Fatalf("port 0 should never open firewall")
	}
	if OpenFirewallPort("test", -1) {
		t.Fatalf("negative port should never open firewall")
	}
	if OpenFirewallPort("test", 70000) {
		t.Fatalf("out-of-range port should never open firewall")
	}
	if validIfaceName("wlan0; rm -rf /") {
		t.Fatalf("shell metacharacter in iface should be rejected")
	}
	if !validIfaceName("wlan0") {
		t.Fatalf("expected wlan0 to be valid")
	}
}
