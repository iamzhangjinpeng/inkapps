package screensaver

import (
	"net"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// HasActiveNetwork performs a fast (<1ms) check for any UP non-loopback, non-USB network interface
// with a global unicast address, allowing offline Kindles (even with usb0 up) to skip HTTP timeouts immediately.
func HasActiveNetwork() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return true // cannot inspect; let caller attempt HTTP
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if strings.HasPrefix(strings.ToLower(iface.Name), "usb") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && !ipnet.IP.IsLoopback() && ipnet.IP.IsGlobalUnicast() {
				return true
			}
		}
	}
	return false
}

type ifaceAddr struct {
	name string
	ip   net.IP
}

// LocalIPv4 returns the best non-loopback, non-link-local LAN IPv4 address.
// It skips Kindle USB gadget interfaces (usb*) and prefers Wi-Fi/Ethernet interfaces (wlan*, wl*, en*).
func LocalIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var cands []ifaceAddr
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			cands = append(cands, ifaceAddr{name: iface.Name, ip: ipNet.IP})
		}
	}
	return pickBestIPv4(cands)
}

func pickBestIPv4(cands []ifaceAddr) string {
	var fallback string
	for _, c := range cands {
		name := strings.ToLower(c.name)
		if strings.HasPrefix(name, "usb") {
			// Skip Kindle USB gadget network (usb0 192.168.15.x) so phones get the Wi-Fi IP.
			continue
		}
		v4 := c.ip.To4()
		if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
			continue
		}
		ipStr := v4.String()
		if strings.HasPrefix(name, "wlan") || strings.HasPrefix(name, "wl") || strings.HasPrefix(name, "en") {
			return ipStr
		}
		if fallback == "" {
			fallback = ipStr
		}
	}
	return fallback
}

// OpenFirewallPort temporarily inserts an INPUT ACCEPT rule for tcp/port on Linux (Kindle).
// Returns true only if this call actually inserted the rule (so CloseFirewallPort won't remove pre-existing rules).
func OpenFirewallPort(port int) bool {
	if runtime.GOOS != "linux" || port <= 0 || port > 65535 {
		return false
	}
	ipt, err := exec.LookPath("iptables")
	if err != nil {
		return false
	}
	p := strconv.Itoa(port)
	if exec.Command(ipt, "-C", "INPUT", "-p", "tcp", "--dport", p, "-j", "ACCEPT").Run() == nil {
		return false
	}
	return exec.Command(ipt, "-I", "INPUT", "1", "-p", "tcp", "--dport", p, "-j", "ACCEPT").Run() == nil
}

// CloseFirewallPort removes a temporary INPUT ACCEPT rule for tcp/port on Linux.
func CloseFirewallPort(port int) {
	if runtime.GOOS != "linux" || port <= 0 || port > 65535 {
		return
	}
	ipt, err := exec.LookPath("iptables")
	if err != nil {
		return
	}
	p := strconv.Itoa(port)
	_ = exec.Command(ipt, "-D", "INPUT", "-p", "tcp", "--dport", p, "-j", "ACCEPT").Run()
}
