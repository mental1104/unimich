//go:build linux

// 个人 NAS 的只读 UUID 文件视图。只读原片接口，不读取数据库或物理路径。
package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

func run() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(home, "UnimichMedia", "Originals"))
	if err != nil {
		return err
	}
	origin, err := os.ReadFile(filepath.Join(home, ".local/share/unimich-nasfs/origin"))
	if err != nil {
		return err
	}
	u, err := url.Parse(strings.TrimSpace(string(origin)))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return os.ErrInvalid
	}
	if len(os.Args) != 2 {
		return os.ErrInvalid
	}
	switch os.Args[1] {
	case "ensure":
		// 已挂载时沿用现有会话。校验来源后才从标准输入接收只读凭据。
		var st syscall.Statfs_t
		if err := syscall.Statfs(dir, &st); err != nil {
			return err
		}
		if st.Type == 0x65735546 {
			return nil
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		cmd := exec.Command(exe, "serve")
		cmd.Stdin = os.Stdin
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		for i := 0; i < 80; i++ {
			time.Sleep(100 * time.Millisecond)
			if syscall.Statfs(dir, &st) == nil && st.Type == 0x65735546 {
				return nil
			}
		}
		return os.ErrDeadlineExceeded
	case "serve":
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 8192))
		if err != nil {
			return err
		}
		base, key, ok := strings.Cut(string(data), "\n")
		if !ok || base != u.String() || strings.TrimSpace(key) == "" {
			return os.ErrInvalid
		}
		r := &root{origin: base, key: strings.TrimSpace(key), client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
		// SMB 守护进程需要检查属性。内核按所属用户和 0500/0400 控制访问。
		s, err := fs.Mount(dir, r, &fs.Options{RootStableAttr: &fs.StableAttr{Ino: 1}, UID: uint32(os.Getuid()), GID: uint32(os.Getgid()), MountOptions: fuse.MountOptions{AllowOther: true, Options: []string{"ro", "default_permissions", "noexec"}, Name: "unimich"}})
		if err != nil {
			return err
		}
		s.Wait()
		return nil
	}
	return os.ErrInvalid
}
func main() {
	if run() != nil {
		fmt.Fprintln(os.Stderr, "NAS UUID mount unavailable")
		os.Exit(1)
	}
}
