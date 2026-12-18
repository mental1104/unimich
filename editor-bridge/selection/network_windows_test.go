package selection

import (
	"net/netip"
	"testing"
)

func TestMappedRoot(t *testing.T) {
	ip := netip.MustParseAddr("192.168.1.10")
	other := ip.Next()
	lookup := func(host string) []netip.Addr {
		return map[string][]netip.Addr{"nas": {ip}, "other": {other}, "both": {ip, other}}[host]
	}
	shares := []string{"\\\\nas\\share", "\\\\nas\\home\\sub", "\\\\other\\home", "\\\\both\\home", "\\\\unknown\\home", "\\\\nas\\HOME"}
	const mapped = "\\\\nas\\home\\UnimichMedia\\Originals"
	const fallback = "\\\\192.168.1.10\\home\\UnimichMedia\\Originals"
	for _, online := range []bool{false, true} {
		root := mappedRoot(ip, shares, lookup, func(path string) bool {
			if path != mapped {
				t.Fatal("unexpected probe", path)
			}
			return online
		})
		if online && root != mapped || !online && root != fallback {
			t.Fatal(root)
		}
	}
}
