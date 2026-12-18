package selection

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// 只查询当前登录会话已有的映射，不创建连接或访问凭据。
func networkRoot(ip netip.Addr) string {
	getConnection := syscall.NewLazyDLL("mpr.dll").NewProc("WNetGetConnectionW")
	var shares []string
	for letter := 'A'; letter <= 'Z'; letter++ {
		drive := [...]uint16{uint16(letter), ':', 0}
		var remote [512]uint16
		size := uint32(len(remote))
		result, _, _ := getConnection.Call(uintptr(unsafe.Pointer(&drive[0])), uintptr(unsafe.Pointer(&remote[0])), uintptr(unsafe.Pointer(&size)))
		if result == 0 {
			shares = append(shares, syscall.UTF16ToString(remote[:]))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return mappedRoot(ip, shares, func(host string) []netip.Addr {
		ips, _ := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
		return ips
	}, func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.IsDir()
	})
}

func mappedRoot(ip netip.Addr, shares []string, lookup func(string) []netip.Addr, accessible func(string) bool) string {
	const suffix = "\\home\\UnimichMedia\\Originals"
	for _, share := range shares {
		host, name, ok := strings.Cut(strings.TrimPrefix(share, "\\\\"), "\\")
		if !ok || !strings.HasPrefix(share, "\\\\") || !strings.EqualFold(name, "home") ||
			host == "" || strings.ContainsAny(host, "/:@?") || strings.Trim(host, ". ") != host {
			continue
		}
		// 只接受明确对应配置地址的主机，避免误用其他 NAS 的同名共享。
		ips := lookup(host)
		if len(ips) == 1 && ips[0] == ip {
			root := "\\\\" + host + suffix
			if accessible(root) {
				return root
			}
		}
	}
	return "\\\\" + ip.String() + suffix
}
