//go:build linux

// 个人 NAS 的只读 UUID 文件视图。只读原片接口，不读取数据库或物理路径。
package main

import (
	"errors"
	"fmt"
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
	parent, err := filepath.EvalSymlinks(filepath.Join(home, "UnimichMedia"))
	if err != nil {
		return err
	}
	dir := filepath.Join(parent, "Originals")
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
	case "status":
		ok, err := mounted(dir, false)
		if errors.Is(err, syscall.ENOTCONN) || (err == nil && !ok) {
			return os.ErrNotExist
		}
		if err != nil {
			return err
		}
		return nil
	case "ensure":
		if ready, err := mounted(dir, false); ready {
			return nil
		} else if err != nil && !errors.Is(err, syscall.ENOTCONN) {
			return err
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
			if ready, _ := mounted(dir, false); ready {
				return nil
			}
		}
		return os.ErrDeadlineExceeded
	case "serve", "restore", "provision":
		client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		var key string
		if os.Args[1] == "restore" {
			if ready, _ := mounted(dir, false); ready {
				return nil
			}
			key, err = savedKey(privateDir(), u.String())
		} else {
			key, err = credential(os.Stdin, u.String())
		}
		if err != nil {
			return err
		}
		if os.Args[1] == "provision" {
			return provision(privateDir(), u.String(), key, client)
		}
		lock, err := os.Open(parent)
		if err != nil {
			return err
		}
		defer lock.Close()
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return err
		}
		if ready, err := mounted(dir, true); err != nil || ready {
			return err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return os.ErrInvalid
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			return os.ErrInvalid
		}
		r := &root{origin: u.String(), key: key, client: client}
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
	if err := run(); err != nil {
		if len(os.Args) == 2 && os.Args[1] == "status" && err == os.ErrNotExist {
			os.Exit(3)
		}
		fmt.Fprintln(os.Stderr, "NAS UUID mount unavailable")
		os.Exit(1)
	}
}
