package selection

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed aliases.sh
var aliasScript string

var batchPath = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}/[0-9]{6}-[A-Z2-7]{8}$`)

// 仅同步由本机 UUID 挂载生成的批次。文件名作为标准输入数据传递，不拼接进远程命令。
func aliasInput(home, root string) (string, error) {
	rel, err := filepath.Rel(filepath.Join(home, "Unimich Media"), root)
	if err != nil || !batchPath.MatchString(rel) {
		return "", os.ErrInvalid
	}
	data, err := os.ReadFile(filepath.Join(root, "selection.tsv"))
	if err != nil {
		return "", err
	}
	var input strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		id, path, _ := strings.Cut(line, "\t")
		name := filepath.Base(path)
		if !valid(id, name) || path != "Media/"+id+"/"+name || strings.ContainsRune(name, 0) {
			return "", os.ErrInvalid
		}
		file := id + strings.ToLower(filepath.Ext(name))
		target, err := os.Readlink(filepath.Join(root, path))
		if err != nil || target != filepath.Join(home, "NAS", "UnimichUUID", "Originals", file) {
			return "", os.ErrInvalid
		}
		input.WriteString(rel + "\t" + id + "\t" + name + "\t" + file + "\n")
	}
	return input.String(), nil
}

func SyncAliases(root, origin string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(home, ".config/unimich/resolve.json"))
	if err != nil {
		return err
	}
	var cfg Share
	if err = json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	if !cfg.ResolveAliases && origin != "" {
		return nil
	}
	if !cfg.ResolveAliases || (origin != "" && cfg.Origin != origin) {
		return errors.New("请核对 ResolveAliases 配置与图库来源")
	}
	ip, err := netip.ParseAddr(cfg.Host)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return os.ErrInvalid
	}
	input, err := aliasInput(home, root)
	if err != nil {
		return errors.New("请检查素材批次目录、清单和 UUID 引用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=4", cfg.Host, aliasScript)
	cmd.Stdin = strings.NewReader(input)
	if cmd.Run() != nil {
		return errors.New("跨平台素材链接同步失败，请检查 NAS 连接、权限或已有同名文件")
	}
	return nil
}

// ProbeClip 只抽查标准批次的 UUID 原片，不打开批次中指向任意位置的链接。
func ProbeClip(media string) (bool, error) {
	days, err := os.ReadDir(filepath.Join(media, "Resolve"))
	if err != nil {
		return false, err
	}
	for i := len(days) - 1; i >= 0; i-- {
		if !days[i].IsDir() {
			continue
		}
		day := days[i].Name()
		root := filepath.Join(media, "Resolve", day)
		batches, err := os.ReadDir(root)
		if err != nil {
			return false, err
		}
		for j := len(batches) - 1; j >= 0; j-- {
			b := batches[j]
			if !b.IsDir() || !batchPath.MatchString(day+"/"+b.Name()) {
				continue
			}
			base := filepath.Join(root, b.Name(), "Media")
			ids, err := os.ReadDir(base)
			if err != nil {
				return false, err
			}
			for _, d := range ids {
				if !d.IsDir() || !uuid.MatchString(d.Name()) {
					continue
				}
				files, err := os.ReadDir(filepath.Join(base, d.Name()))
				if err != nil {
					return false, err
				}
				for _, f := range files {
					if video.MatchString(f.Name()) {
						_, err := source(filepath.Join(media, "Originals"), d.Name(), f.Name(), 0)
						return true, err
					}
				}
			}
		}
	}
	return false, nil
}
