package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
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

func checkMountPaths(media, music string) error {
	for _, path := range []string{filepath.Join(media, "Originals"), filepath.Join(media, "Resolve"), music} {
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			return fmt.Errorf("directory unavailable: %s", filepath.Base(path))
		}
	}
	return nil
}

func mountResolve(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "unimich", "resolve.json"))
	if os.IsNotExist(err) {
		return nil
	}
	var cfg selection.Share
	if err != nil || json.Unmarshal(data, &cfg) != nil {
		return errors.New("invalid resolve.json")
	}
	if cfg.ResolveAutoMount != nil && !*cfg.ResolveAutoMount {
		return nil
	}
	ip, err := netip.ParseAddr(cfg.Host)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return errors.New("invalid NAS IPv4")
	}
	switch runtime.GOOS {
	case "darwin":
		// SSH 暂不可用时仍尝试恢复 SMB，避免影响已经在线的素材和音乐。
		var nasErr error
		if cfg.StartNAS {
			nasErr = recoverNAS(func() (bool, error) { return selection.NASReady(ip) }, startNAS)
		}
		media, e1 := selection.MountResolveShare(home, ip, false)
		root, e2 := selection.MountResolveShare(home, ip, true)
		if e1 != nil || e2 != nil {
			return errors.Join(nasErr, e1, e2)
		}
		return errors.Join(nasErr, checkMountPaths(media, filepath.Join(root, "music")))
	case "windows":
		if len(args) != 1 {
			return errors.New("missing SMB server name")
		}
		root, err := shareRoot(args[0], ip, net.DefaultResolver.LookupNetIP)
		if err != nil {
			return err
		}
		// 访问保存的 UNC 触发当前用户的 SMB 重连，不重建盘符。
		return checkMountPaths(filepath.Join(root, "UnimichMedia"), filepath.Join(root, "music"))
	}
	return errors.New("unsupported platform")
}

// 复用已授权的选片器助手和原有匿名管道。辅助进程的退出码不能替代 NAS 挂载检查。
func recoverNAS(probe func() (bool, error), start func() error) error {
	ready, err := probe()
	if err != nil || ready {
		return err
	}
	if err := start(); err != nil {
		return err
	}
	ready, err = probe()
	if err != nil {
		return err
	}
	if !ready {
		return errors.New("NAS UUID service did not start")
	}
	return nil
}

func startNAS() error { return runNASHelper("1") }

func runNASHelper(mode string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	helper := filepath.Join(filepath.Dir(exe), "desktop", "UnimichPicker.app", "Contents", "MacOS", "UnimichPicker")
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, helper, "resolve")
	cmd.Env = append(os.Environ(), "UNIMICH_NAS_RECOVERY="+mode)
	return cmd.Run()
}
