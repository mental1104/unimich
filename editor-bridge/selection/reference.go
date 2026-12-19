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
	Origin, Host     string
	StartNAS         bool
	ResolveAliases   bool
	ResolveAutoMount *bool
}

func nasCommand(ctx context.Context, ip netip.Addr, action string) *exec.Cmd {
	return exec.CommandContext(ctx, "ssh", "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=4", ip.String(), ".local/share/unimich-nasfs/nasfs "+action)
}

// 状态探测不传密钥。仅约定的缺失状态允许启动；网络失败、未知版本及其他挂载均不触发授权。
func NASReady(ip netip.Addr) (bool, error) {
	if !ip.Is4() || !ip.IsPrivate() {
		return false, os.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := nasCommand(ctx, ip, "status").Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 3 {
		return false, nil
	}
	return err == nil, err
}

func (s Client) ResolveRoot() (string, error) { return s.resolveRoot(false) }

// 只有显式部署时才允许向 NAS 的私有目录写入当前只读授权。
func (s Client) ProvisionNAS() error {
	_, err := s.resolveRoot(true)
	return err
}
func (s Client) resolveRoot(provision bool) (string, error) {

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
	if provision {
		if !cfg.StartNAS || runtime.GOOS != "darwin" {
			return "", os.ErrPermission
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		cmd := nasCommand(ctx, ip, "provision")
		cmd.Stdin = strings.NewReader(s.base + "\n" + s.key)
		if cmd.Run() != nil {
			return "", errors.New("NAS credential provisioning failed")
		}
		return "", nil
	}
	if cfg.StartNAS {

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := nasCommand(ctx, ip, "ensure")
		cmd.Stdin = strings.NewReader(s.base + "\n" + s.key)
		if cmd.Run() != nil {
			return "", errors.New("NAS UUID 服务启动失败，请检查 SSH 连接")
		}
	}
	if runtime.GOOS == "windows" {
		return networkRoot(ip), nil
	}
	mount, err := MountResolveShare(home, ip, false)
	if err != nil {
		return "", err
	}
	return filepath.Join(mount, "Originals"), nil
}

// MountResolveShare 只复用登录会话的 SMB 认证。音乐和 UUID 路径必须与 Resolve 映射一致。
func MountResolveShare(home string, ip netip.Addr, fullHome bool) (string, error) {
	if !ip.Is4() || !ip.IsPrivate() {
		return "", os.ErrInvalid
	}
	dir, share := "UnimichUUID", "/home/UnimichMedia"
	if fullHome {
		dir, share = "UnimichHome", "/home"
	}
	base := filepath.Join(home, "NAS")
	mount := filepath.Join(base, dir)
	for _, path := range []string{base, mount} {
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return "", os.ErrInvalid
		}
	}
	remote := "//" + ip.String() + share
	data, err := exec.Command("/sbin/mount").Output()
	if err != nil {
		return "", err
	}
	ok, occupied := mountState(string(data), mount, remote)
	if ok {
		return mount, nil
	}
	if occupied {
		return "", errors.New("mount point in use")
	}
	entries, err := os.ReadDir(mount)
	if err != nil || len(entries) != 0 {
		return "", errors.New("mount point not empty or inaccessible")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// 选片器与登录任务可能同时到达，以最终实际挂载为准。
	_ = exec.CommandContext(ctx, "/sbin/mount_smbfs", "-N", "-o", "ro,nobrowse", remote, mount).Run()
	data, err = exec.Command("/sbin/mount").Output()
	if ok, _ = mountState(string(data), mount, remote); err != nil || !ok {
		return "", errors.New("NAS 只读共享未连接，请在访达连接 home 后重试。未下载原片")
	}
	return mount, nil
}

func mountState(data, dir, remote string) (ready, occupied bool) {
	for _, line := range strings.Split(data, "\n") {
		source, flags, ok := strings.Cut(line, " on "+dir+" (")
		if !ok {
			continue
		}
		if _, host, found := strings.Cut(source, "@"); found {
			source = "//" + host
		}
		return source == remote && strings.HasPrefix(flags, "smbfs, ") && strings.Contains(", "+strings.TrimSuffix(flags, ")")+",", ", read-only,"), true
	}
	return false, false
}

// Resolve 只依赖 UUID 和媒体扩展名。文件名、目录、容器路径均不参与原片寻址。
func source(mount, id, name string, size int64) (string, error) {
	if !uuid.MatchString(id) || !valid(id, name) {
		return "", os.ErrInvalid
	}
	src := filepath.Join(mount, id+strings.ToLower(filepath.Ext(name)))
	file, err := openReference(src)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || size > 0 && info.Size() != size {
		return "", os.ErrInvalid
	}
	// SMB 可能允许打开文件，但拒绝随机读取。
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

// ResolveMounted 只认预期主机上的只读挂载，避免把断开后留下的本地目录当成共享。
func ResolveMounted(home string, ip netip.Addr, full bool) bool {
	dir, share := "UnimichUUID", "/home/UnimichMedia"
	if full {
		dir, share = "UnimichHome", "/home"
	}
	data, err := exec.Command("/sbin/mount").Output()
	ok, _ := mountState(string(data), filepath.Join(home, "NAS", dir), "//"+ip.String()+share)
	return err == nil && ok
}
