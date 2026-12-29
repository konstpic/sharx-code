// Package netinfo reports the host's live interface addresses per IP family.
package netinfo

import (
	"net"
	"sort"
)

// Interfaces is the {"ipv4": [...], "ipv6": [...]} shape shared by the node
// worker and the balancer agent (GET /api/v1/status "interfaces") and shown in
// the panel so the operator can pick the address to use for the server.
type Interfaces struct {
	IPv4 []string `json:"ipv4"`
	IPv6 []string `json:"ipv6"`
}

// HostInterfaces lists the non-loopback, non-link-local unicast addresses of the
// host's up interfaces. IPv6 literals are returned without brackets.
func HostInterfaces() Interfaces {
	out := Interfaces{IPv4: []string{}, IPv6: []string{}}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				out.IPv4 = append(out.IPv4, v4.String())
			} else {
				out.IPv6 = append(out.IPv6, ip.String())
			}
		}
	}
	out.IPv4 = uniqueSorted(out.IPv4)
	out.IPv6 = uniqueSorted(out.IPv6)
	return out
}

func uniqueSorted(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	sort.Strings(in)
	out := in[:0]
	for i, v := range in {
		if i == 0 || v != in[i-1] {
			out = append(out, v)
		}
	}
	return out
}
