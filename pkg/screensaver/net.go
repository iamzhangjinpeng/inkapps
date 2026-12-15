package screensaver

import "net"

// HasActiveNetwork performs a fast (<1ms) check for any UP non-loopback network interface
// with a global unicast address, allowing offline Kindles to skip HTTP timeouts immediately.
func HasActiveNetwork() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return true // cannot inspect; let caller attempt HTTP
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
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
