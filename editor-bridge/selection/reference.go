package selection

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// 只信任本机配置的服务器和共享。服务端返回的路径不能决定挂载地址。
type Share struct {
	Origin, Host string
}

func (s Client) ResolveRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(home, ".config/unimich/resolve.json"))
	var cfg Share
	if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.Origin != s.base || cfg.Host == "" || strings.ContainsAny(cfg.Host, "/@: \r\n") {
		return "", errors.New("请先配置此图库的只读 NAS 共享，未下载原片")
	}
	mount := filepath.Join(home, "NAS", "UnimichHome")
	if err := os.MkdirAll(mount, 0700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(mount); err != nil || !info.IsDir() {
		return "", os.ErrInvalid
	}
	remote := "//" + cfg.Host + "/home"
	if !mounted(mount, remote) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if exec.CommandContext(ctx, "/sbin/mount_smbfs", "-N", "-o", "ro,nobrowse", remote, mount).Run() != nil || !mounted(mount, remote) {
			return "", errors.New("NAS 只读共享未连接，请在访达连接 home 后重试。未下载原片")
		}
	}
	return mount, nil
}

func mounted(dir, remote string) bool {
	data, err := exec.Command("/sbin/mount").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		source, flags, ok := strings.Cut(line, " on "+dir+" (smbfs, ")
		if !ok {
			continue
		}
		if _, host, found := strings.Cut(source, "@"); found {
			source = "//" + host
		}
		if source == remote && strings.Contains(", "+strings.TrimSuffix(flags, ")")+",", ", read-only,") {
			return true
		}
	}
	return false
}

func reference(mount, original, dst string, size int64) error {
	const prefix = "/mnt/synology-photos/"
	rel, ok := strings.CutPrefix(original, prefix)
	if !ok || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsAny(rel, "\r\n\\") || !strings.EqualFold(filepath.Ext(original), filepath.Ext(dst)) {
		return os.ErrInvalid
	}
	base := filepath.Join(mount, "Photos")
	if tail, review := strings.CutPrefix(rel, "ImmichUploadReview/"); review {
		base = filepath.Join(mount, "Download/Photos/UploadReview")
		rel = tail
	}
	src := filepath.Join(base, rel)
	real, err := filepath.EvalSymlinks(src)
	if err != nil || real != src {
		return os.ErrInvalid
	}
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || size > 0 && info.Size() != size {
		return os.ErrInvalid
	}
	return os.Symlink(src, dst)
}
