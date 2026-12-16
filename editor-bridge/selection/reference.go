package selection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// 只信任本机配置的服务器和共享。服务端返回的路径不能决定挂载地址。
var resolveMount sync.Mutex

type Share struct {
	Origin, Host string
	StartNAS     bool
}

func (s Client) ResolveRoot() (string, error) {
	resolveMount.Lock()
	defer resolveMount.Unlock()
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(home, ".config/unimich/resolve.json"))
	var cfg Share
	if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.Origin != s.base || cfg.Host == "" || strings.ContainsAny(cfg.Host, "/@: \r\n") {
		return "", errors.New("请先配置此图库的只读 NAS 共享，未下载原片")
	}
	ip, err := netip.ParseAddr(cfg.Host)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return "", errors.New("请配置 NAS 局域网 IPv4 地址")
	}
	if cfg.StartNAS {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "ssh", "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=4", cfg.Host, ".local/share/unimich-nasfs/nasfs ensure")
		cmd.Stdin = strings.NewReader(s.base + "\n" + s.key)
		if cmd.Run() != nil {
			return "", errors.New("NAS UUID 服务启动失败，请检查 SSH 连接")
		}
	}
	if runtime.GOOS == "windows" {
		return filepath.FromSlash("//" + cfg.Host + "/home/UnimichMedia/Originals"), nil
	}
	mount := filepath.Join(home, "NAS", "UnimichUUID")
	if err := os.MkdirAll(mount, 0700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(mount); err != nil || !info.IsDir() {
		return "", os.ErrInvalid
	}
	remote := "//" + cfg.Host + "/home/UnimichMedia"
	if !mounted(mount, remote) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if exec.CommandContext(ctx, "/sbin/mount_smbfs", "-N", "-o", "ro,nobrowse", remote, mount).Run() != nil || !mounted(mount, remote) {
			return "", errors.New("NAS 只读共享未连接，请在访达连接 home 后重试。未下载原片")
		}
	}
	return filepath.Join(mount, "Originals"), nil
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

// Resolve 只依赖 UUID 和媒体扩展名。文件名、目录、容器路径均不参与原片寻址。
func source(mount, id, name string, size int64) (string, error) {
	if !uuid.MatchString(id) || !valid(id, name) {
		return "", os.ErrInvalid
	}
	src := filepath.Join(mount, id+strings.ToLower(filepath.Ext(name)))
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || size > 0 && info.Size() != size {
		return "", os.ErrInvalid
	}
	// SMB 可能允许读取属性，但拒绝实际打开或随机读取。
	file, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer file.Close()
	var sample [1]byte
	for _, offset := range []int64{0, info.Size() - 1} {
		if _, err := file.ReadAt(sample[:], offset); err != nil {
			return "", err
		}
	}
	return src, nil
}

// Windows 拖放直接交付 UNC 文件，避免要求本地符号链接权限。
func (s Client) NetworkFiles(ids []string, mount string) ([]string, error) {
	paths := make([]string, 0, len(ids))
	for i, id := range ids {
		a, err := s.asset(id)
		if err != nil || a.Offline {
			return nil, referenceError(i)
		}
		path, err := source(mount, id, a.OriginalFileName, a.ExifInfo.FileSizeInByte)
		if err != nil {
			return nil, referenceError(i)
		}
		paths = append(paths, path)
	}
	return paths, nil
}
func referenceError(i int) error {
	return fmt.Errorf("第 %d 项无法读取，请检查 NAS UUID 服务、原片权限或离线状态。已保留选择", i+1)
}
