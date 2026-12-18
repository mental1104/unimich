// Command resolve-mount checks Resolve's media paths in the logged-in user's SMB session.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"github.com/mental1104/unimich/editor-bridge/selection"
)

func shareRoot(host string, ip netip.Addr, lookup func(context.Context, string, string) ([]netip.Addr, error)) (string, error) {
	if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`).MatchString(host) || !ip.Is4() || !ip.IsPrivate() {
		return "", os.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ips, err := lookup(ctx, "ip4", host)
	if err != nil || len(ips) != 1 || ips[0] != ip {
		return "", errors.New("SMB host does not resolve to configured NAS")
	}
	return "\\\\" + host + "\\home", nil
}

func check(media, music string) error {
	for _, path := range []string{filepath.Join(media, "Originals"), filepath.Join(media, "Resolve"), music} {
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			return fmt.Errorf("directory unavailable: %s", filepath.Base(path))
		}
	}
	return nil
}

func run() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "unimich", "resolve.json"))
	var cfg selection.Share
	if err != nil || json.Unmarshal(data, &cfg) != nil {
		return errors.New("invalid resolve.json")
	}
	ip, err := netip.ParseAddr(cfg.Host)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return errors.New("invalid NAS IPv4")
	}
	switch runtime.GOOS {
	case "darwin":
		media, e1 := selection.MountResolveShare(home, ip, false)
		root, e2 := selection.MountResolveShare(home, ip, true)
		if e1 != nil || e2 != nil {
			return errors.Join(e1, e2)
		}
		return check(media, filepath.Join(root, "music"))
	case "windows":
		if len(os.Args) != 2 {
			return errors.New("missing SMB server name")
		}
		root, err := shareRoot(os.Args[1], ip, net.DefaultResolver.LookupNetIP)
		if err != nil {
			return err
		}
		// 访问保存的 UNC 触发当前用户的 SMB 重连，不重建盘符。
		return check(filepath.Join(root, "UnimichMedia"), filepath.Join(root, "music"))
	}
	return errors.New("unsupported platform")
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Resolve SMB directories ready")
}
