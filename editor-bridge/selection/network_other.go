//go:build !windows

package selection

import "net/netip"

func networkRoot(ip netip.Addr) string {
	return "//" + ip.String() + "/home/UnimichMedia/Originals"
}
