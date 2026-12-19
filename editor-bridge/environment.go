package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/unimich/editor-bridge/selection"
)

type health struct{ Name, State, Detail string }
type probe struct {
	name string
	run  func() (string, string)
}

func result(ok bool, yes, no string) (string, string) {
	if ok {
		return "ok", yes
	}
	return "fail", no
}

// 独立进程内并发检查。即使 SMB 系统调用长期阻塞也能按时交付其余结果。
func inspect(ctx context.Context, checks []probe) []health {
	rows := make([]health, len(checks))
	type entry struct {
		i             int
		state, detail string
	}
	done := make(chan entry, len(checks))
	for i, p := range checks {
		rows[i] = health{p.name, "fail", "响应超时，检查网络后重试"}
		go func() { s, d := p.run(); done <- entry{i, s, d} }()
	}
	for range checks {
		select {
		case e := <-done:
			rows[e.i].State, rows[e.i].Detail = e.state, e.detail
		case <-ctx.Done():
			return rows
		}
	}
	return rows
}

func pingGallery(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	c := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Get(base + "/api/server/ping")
	if err != nil {
		return false
	}
	defer r.Body.Close()
	var reply struct{ Res string }
	return r.StatusCode == 200 && json.NewDecoder(r.Body).Decode(&reply) == nil && reply.Res == "pong"
}

func postgres(host string) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, "5432"), 3*time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	// PostgreSQL SSLRequest 仅验证网关后端响应，不提交账号或打开工程。
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err = c.Write([]byte{0, 0, 0, 8, 4, 210, 22, 47}); err != nil {
		return false
	}
	var b [1]byte
	n, err := c.Read(b[:])
	return err == nil && n == 1 && (b[0] == 'S' || b[0] == 'N')
}

func mappings(data, home, server string, win bool) bool {
	roots := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if ok && strings.HasPrefix(key, "Site.1.FS.") {
			roots[key] = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(value), "\\", "/"), "/")
		}
	}
	pairs := map[string]string{"/home/UnimichMedia/Originals": "/NAS/UnimichUUID/Originals", "/home/UnimichMedia/Resolve": "/Unimich Media", "/home/music": "/NAS/UnimichHome/music"}
	for key, root := range roots {
		if !strings.HasSuffix(key, ".Root") {
			continue
		}
		mapped := roots[strings.TrimSuffix(key, "Root")+"MappedRoot"]
		if win {
			root, mapped = mapped, root
		}
		for suffix, local := range pairs {
			if !strings.HasSuffix(root, local) || !strings.HasSuffix(mapped, suffix) {
				continue
			}
			mac := strings.TrimSuffix(root, local)
			host := strings.TrimLeft(strings.TrimSuffix(mapped, suffix), "/")
			if !strings.HasPrefix(mac, "/Users/") || strings.ContainsAny(host, "/\\") || host == "" || (!win && home != mac) || (win && !strings.HasPrefix(mapped, "//")) {
				continue
			}
			if home == "" {
				home = mac
			}
			if server == "" {
				server = host
			}
			if home == mac && strings.EqualFold(host, server) {
				delete(pairs, suffix)
			}
		}
	}
	return len(pairs) == 0
}

func environment(repair bool, args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	var cfg selection.Share
	data, err := os.ReadFile(filepath.Join(home, ".config", "unimich", "resolve.json"))
	ipOK := err == nil && json.Unmarshal(data, &cfg) == nil
	ip, err := netip.ParseAddr(cfg.Host)
	encode := json.NewEncoder(os.Stdout).Encode
	if !ipOK || err != nil || !ip.Is4() || !ip.IsPrivate() {
		return encode([]health{{"连接配置", "fail", "检查 resolve.json 中的 NAS 局域网 IPv4 地址"}})
	}
	enabled := cfg.ResolveAutoMount == nil || *cfg.ResolveAutoMount
	var before []health
	if repair {
		if !enabled {
			before = []health{{"自动修复", "skip", "已关闭自动挂载，保留当前设置"}}
		} else {
			ch := make(chan error, 1)
			go func() { ch <- mountResolve(args) }()
			select {
			case err := <-ch:
				s, d := result(err == nil, "已执行挂载任务，下方为复检结果", "挂载任务未完成，请查看下方结果")
				before = []health{{"自动修复", s, d}}
			case <-time.After(45 * time.Second):
				before = []health{{"自动修复", "fail", "重连超时，检查系统共享登录"}}
			}
		}
	}
	win := runtime.GOOS == "windows"
	media, music := filepath.Join(home, "NAS", "UnimichUUID"), filepath.Join(home, "NAS", "UnimichHome", "music")
	prefs := filepath.Join(home, "Library", "Preferences", "Blackmagic Design", "DaVinci Resolve", "config.dat")
	server := ""
	if win {
		prefs = filepath.Join(os.Getenv("APPDATA"), "Blackmagic Design", "DaVinci Resolve", "Preferences", "config.dat")
		media, music = "", ""
		if len(args) == 1 {
			if root, e := shareRoot(args[0], ip, net.DefaultResolver.LookupNetIP); e == nil {
				server = args[0]
				media = filepath.Join(root, "UnimichMedia")
				music = filepath.Join(root, "music")
			}
		}
	}
	dir := func(path string, full bool) bool {
		if path == "" || (!win && !selection.ResolveMounted(home, ip, full)) {
			return false
		}
		info, e := os.Stat(path)
		return e == nil && info.IsDir()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	checks := []probe{
		{"Unimich 图库", func() (string, string) {
			return result(pingGallery(cfg.Origin), "站点响应正常，未验证登录", "检查图库地址、网络和 HTTPS 证书")
		}},
		{"NAS 素材共享", func() (string, string) {
			return result(media != "" && dir(filepath.Join(media, "Resolve"), false), "共享批次目录可访问", "请连接已保存的 home 共享，再重试")
		}},
		{"配乐目录", func() (string, string) {
			return result(dir(music, true), "home/music 可访问", "检查 home 挂载及 music 目录权限")
		}},
		{"UUID 原片读取", func() (string, string) {
			if media == "" || !dir(filepath.Join(media, "Originals"), false) {
				return "fail", "请先恢复 Originals 共享路径"
			}
			found, e := selection.ProbeClip(media)
			if e != nil {
				return "fail", "检查批次、UUID 服务和原片下载授权"
			}
			if !found {
				return "skip", "没有可抽查的视频批次"
			}
			return "ok", "已读取一段视频的首尾数据"
		}},
		{"Resolve 项目库", func() (string, string) {
			return result(postgres(cfg.Host), "PostgreSQL 已响应，未验证登录", "检查 NAS 项目库和 5432 网关")
		}},
		{"跨平台路径映射", func() (string, string) {
			if win && server == "" {
				return "skip", "需先确认唯一的 home 映射"
			}
			b, e := os.ReadFile(prefs)
			if e != nil {
				return "skip", "未找到可读的 Resolve 偏好设置"
			}
			mac := home
			if win {
				mac = ""
			}
			return result(mappings(string(b), mac, server, win), "原片、批次与配乐映射已配置", "在 Resolve 媒体存储中核对三组 Root 和 MappedRoot")
		}},
		{"登录自动挂载", func() (string, string) {
			if !enabled {
				return "skip", "resolve.json 已关闭自动挂载"
			}
			var cmd *exec.Cmd
			if win {
				cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `$t=Get-ScheduledTask -TaskName 'Unimich Resolve Mount' -TaskPath '\' -ErrorAction Stop; if (!$t.Settings.Enabled -or $t.Actions.Execute -ne (Join-Path $env:LOCALAPPDATA 'UnimichPicker\UnimichPicker.exe') -or $t.Actions.Arguments -ne '--resolve-mount'){exit 1}`)
			} else {
				cmd = exec.CommandContext(ctx, "/bin/launchctl", "print", "gui/"+strconv.Itoa(os.Getuid())+"/local.unimich.resolve-mount")
			}
			return result(cmd.Run() == nil, "已注册登录任务", "请重新运行选片器安装程序")
		}},
		{"NAS 开机恢复", func() (string, string) {
			if win || !cfg.StartNAS {
				return "skip", "在配置 SSH 的 Mac 或 NAS 上核验定时器"
			}
			out, e := exec.CommandContext(ctx, "/usr/bin/ssh", "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=4", ip.String(), "systemctl is-enabled unimich-nasfs.timer && systemctl is-active unimich-nasfs.timer").Output()
			if e != nil && len(out) == 0 {
				return "skip", "无法通过 SSH 确认定时器"
			}
			return result(e == nil && strings.TrimSpace(string(out)) == "enabled\nactive", "定时器已启用并运行", "检查 DSM 的 unimich-nasfs.timer")
		}},
	}
	return encode(append(before, inspect(ctx, checks)...))
}
