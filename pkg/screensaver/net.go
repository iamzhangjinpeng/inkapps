package screensaver

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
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
	ip, _ := LocalIPv4WithIface()
	return ip
}

// LocalIPv4WithIface returns both the best LAN IPv4 address and its network interface name.
func LocalIPv4WithIface() (string, string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", ""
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
	return pickBestIPv4WithIface(cands)
}

func pickBestIPv4(cands []ifaceAddr) string {
	ip, _ := pickBestIPv4WithIface(cands)
	return ip
}

func pickBestIPv4WithIface(cands []ifaceAddr) (string, string) {
	var fallbackIP, fallbackIface string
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
			return ipStr, c.name
		}
		if fallbackIP == "" {
			fallbackIP = ipStr
			fallbackIface = c.name
		}
	}
	return fallbackIP, fallbackIface
}

// firewallMarkerPath is scoped per owner app so two apps sharing a port number can never
// delete each other's rule or marker. Content records the exact iface the rule was inserted with
// (empty = unscoped), so Close removes precisely the rule this owner created.
func firewallMarkerPath(owner string, port int) string {
	return filepath.Join("/tmp", fmt.Sprintf("inkapps-fw-%s-%d.owned", sanitizeFirewallOwner(owner), port))
}

// legacyFirewallMarkerPath is the pre-owner marker layout, kept only for one-time upgrade cleanup.
func legacyFirewallMarkerPath(port int) string {
	return filepath.Join("/tmp", fmt.Sprintf("inkapps-fw-%d.owned", port))
}

func sanitizeFirewallOwner(owner string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(owner) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "app"
	}
	return b.String()
}

func validIfaceName(iface string) bool {
	if iface == "" || len(iface) > 16 {
		return false
	}
	for _, r := range iface {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

func firewallRuleArgs(port int, iface string) []string {
	p := strconv.Itoa(port)
	if validIfaceName(iface) {
		return []string{"-i", iface, "-p", "tcp", "--dport", p, "-j", "ACCEPT"}
	}
	return []string{"-p", "tcp", "--dport", p, "-j", "ACCEPT"}
}

// OpenFirewallPort temporarily inserts an INPUT ACCEPT rule for tcp/port on Linux (Kindle),
// scoped to the active Wi-Fi interface when detected, and records per-owner ownership in /tmp so a
// rule leaked by SIGKILL/OOM is still cleaned up on the next clean exit without touching other apps.
// Returns true if this process owns closing the port (newly inserted or adopted from its own crash marker).
func OpenFirewallPort(owner string, port int) bool {
	_, iface := LocalIPv4WithIface()
	return OpenFirewallPortOnIface(owner, port, iface)
}

// OpenFirewallPortOnIface opens tcp/port optionally scoped to iface (empty means any interface).
func OpenFirewallPortOnIface(owner string, port int, iface string) bool {
	if runtime.GOOS != "linux" || port <= 0 || port > 65535 {
		return false
	}
	ipt, err := exec.LookPath("iptables")
	if err != nil {
		return false
	}
	if !validIfaceName(iface) {
		iface = ""
	}
	// One-time upgrade cleanup: drop any pre-owner marker leftover from a crashed older version so
	// its rule cannot linger or be mistaken for another app's ownership.
	cleanupLegacyFirewallMarker(ipt, port)

	marker := firewallMarkerPath(owner, port)
	ruleArgs := firewallRuleArgs(port, iface)
	checkArgs := append([]string{"-C", "INPUT"}, ruleArgs...)
	if exec.Command(ipt, checkArgs...).Run() == nil {
		// Rule already present: own it only if OUR crash marker exists (SIGKILL/OOM recovery).
		// Never adopt a rule we did not create, so Close cannot delete another owner's rule.
		_, serr := os.Stat(marker)
		return serr == nil
	}
	insArgs := append([]string{"-I", "INPUT", "1"}, ruleArgs...)
	if exec.Command(ipt, insArgs...).Run() != nil {
		return false
	}
	_ = os.WriteFile(marker, []byte(iface+"\n"), 0600)
	return true
}

func cleanupLegacyFirewallMarker(ipt string, port int) {
	b, err := os.ReadFile(legacyFirewallMarkerPath(port))
	if err != nil {
		return
	}
	savedIface := strings.TrimSpace(string(b))
	if !validIfaceName(savedIface) {
		savedIface = ""
	}
	delArgs := append([]string{"-D", "INPUT"}, firewallRuleArgs(port, savedIface)...)
	_ = exec.Command(ipt, delArgs...).Run()
	_ = os.Remove(legacyFirewallMarkerPath(port))
}

// CloseFirewallPort removes exactly the INPUT ACCEPT rule this owner recorded for tcp/port and clears
// its marker. Without an ownership marker it does nothing, so it can never delete another app's or a
// user's pre-existing rule.
func CloseFirewallPort(owner string, port int) {
	if runtime.GOOS != "linux" || port <= 0 || port > 65535 {
		return
	}
	ipt, err := exec.LookPath("iptables")
	if err != nil {
		return
	}
	marker := firewallMarkerPath(owner, port)
	b, err := os.ReadFile(marker)
	if err != nil {
		return
	}
	savedIface := strings.TrimSpace(string(b))
	if !validIfaceName(savedIface) {
		savedIface = ""
	}
	delArgs := append([]string{"-D", "INPUT"}, firewallRuleArgs(port, savedIface)...)
	_ = exec.Command(ipt, delArgs...).Run()
	_ = os.Remove(marker)
}
