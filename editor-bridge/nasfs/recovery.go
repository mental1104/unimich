package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func privateDir() string {
	return filepath.Join("/volume1/@unimich-nasfs", strconv.Itoa(os.Getuid()))
}

func securePath(path string, dir bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	mode := os.FileMode(0600)
	if dir {
		mode = 0700
	}
	if info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) || info.Mode().Perm() != mode || info.IsDir() != dir || (!dir && !info.Mode().IsRegular()) {
		return os.ErrPermission
	}
	return nil
}

func credential(input io.Reader, origin string) (string, error) {
	data, err := io.ReadAll(io.LimitReader(input, 8193))
	if err != nil || len(data) > 8192 {
		return "", os.ErrInvalid
	}
	base, key, ok := strings.Cut(string(data), "\n")
	key = strings.TrimSpace(key)
	if !ok || base != origin || key == "" || strings.ContainsAny(key, "\r\n\x00") {
		return "", os.ErrInvalid
	}
	return key, nil
}

func savedKey(dir, origin string) (string, error) {
	path := filepath.Join(dir, "credential")
	if securePath(dir, true) != nil || securePath(path, false) != nil {
		return "", os.ErrPermission
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return credential(f, origin)
}

// 仅显式配置时持久化。先向图库核实只读范围，拒绝管理员、写入和未知权限。
func provision(dir, origin, key string, client *http.Client) error {
	if err := securePath(dir, true); err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodGet, origin+"/api/api-keys/me", nil)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", key)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var meta struct{ Permissions []string }
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&meta) != nil {
		return os.ErrPermission
	}
	var read, download bool
	for _, p := range meta.Permissions {
		switch p {
		case "asset.read":
			read = true
		case "asset.download":
			download = true
		case "asset.view", "album.read":
		default:
			return os.ErrPermission
		}
	}
	if !read || !download {
		return os.ErrPermission
	}
	dest := filepath.Join(dir, "credential")
	if err := securePath(dest, false); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.WriteString(origin + "\n" + key); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), dest)
}
