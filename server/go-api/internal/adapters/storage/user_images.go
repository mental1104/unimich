package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// profileProcessLog 保留最多 64 KiB 的本次转换诊断；超出部分丢弃但返回已消费长度，不阻塞编码进程。
type profileProcessLog struct{ bytes.Buffer }

// Write 接收 p 的工具 stderr，限制内部诊断内存；返回全部输入长度，不将内容作为 HTTP 错误正文。
func (b *profileProcessLog) Write(p []byte) (int, error) {
	n := len(p)
	if left := 65536 - b.Len(); left > 0 {
		if len(p) > left {
			p = p[:left]
		}
		_, _ = b.Buffer.Write(p)
	}
	return n, nil
}

// newProfileFile 在 ownerID 子树内以 O_EXCL 创建 UUID 文件；extension 只来自已验证输入或配置，返回调用方负责关闭的文件及相对路径。
func (s *MediaFiles) newProfileFile(ownerID, extension string) (*os.File, string, error) {
	if len(ownerID) != 36 || strings.ContainsAny(ownerID, "/\\") || !strings.HasPrefix(extension, ".") || strings.ContainsAny(extension, "/\\") {
		return nil, "", errors.New("invalid profile path component")
	}
	raw := make([]byte, 16)
	if _, e := rand.Read(raw); e != nil {
		return nil, "", e
	}
	raw[6] = (raw[6] & 15) | 64
	raw[8] = (raw[8] & 63) | 128
	id := fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:])
	folder := filepath.Join("profile", ownerID)
	if e := s.root.MkdirAll(folder, 0755); e != nil {
		return nil, "", e
	}
	relative := filepath.Join(folder, id+extension)
	file, e := s.root.OpenFile(relative, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0644)
	return file, relative, e
}

// StageProfileImage 在 ctx 下写入 reader 的真实字节并记录 SHA-1；空文件由后续原生解码拒绝，不擅自改成其他错误。
func (s *MediaFiles) StageProfileImage(ctx context.Context, ownerID, name, extension string, reader io.Reader) (domain.StagedMedia, error) {
	if e := ctx.Err(); e != nil {
		return domain.StagedMedia{}, e
	}
	file, path, e := s.newProfileFile(ownerID, extension)
	if e != nil {
		return domain.StagedMedia{}, e
	}
	keep := false
	defer func() {
		_ = file.Close()
		if !keep {
			_ = s.root.Remove(path)
		}
	}()
	hash := sha1.New()
	size, e := io.Copy(io.MultiWriter(file, hash), reader)
	if e != nil {
		return domain.StagedMedia{}, e
	}
	if e = ctx.Err(); e != nil {
		return domain.StagedMedia{}, e
	}
	if e = file.Close(); e != nil {
		return domain.StagedMedia{}, e
	}
	keep = true
	return domain.StagedMedia{Path: filepath.Join(s.location, path), Name: name, Type: "PROFILE", Size: size, Hash: hash.Sum(nil)}, nil
}

// GenerateProfileImage 在 ctx 下运行 libvips 工具，输入/输出仅通过已打开 FD 借用给子进程，避免绝对路径二次解析绕过 os.Root。
// options 是当前服务器配置，不从客户端接收命令；进程不继承数据库/会话秘密，失败只撤销本方法新建的输出。
func (s *MediaFiles) GenerateProfileImage(ctx context.Context, ownerID string, input domain.StagedMedia, options domain.ProfileImageOptions) (domain.StagedMedia, error) {
	if e := ctx.Err(); e != nil {
		return domain.StagedMedia{}, e
	}
	relative, e := filepath.Rel(s.location, input.Path)
	prefix := filepath.Join("profile", ownerID) + string(filepath.Separator)
	if e != nil || !filepath.IsLocal(relative) || !strings.HasPrefix(relative, prefix) {
		return domain.StagedMedia{}, errors.New("invalid owned profile input")
	}
	source, e := s.root.Open(relative)
	if e != nil {
		return domain.StagedMedia{}, e
	}
	defer source.Close()
	output, path, e := s.newProfileFile(ownerID, "."+options.Format)
	if e != nil {
		return domain.StagedMedia{}, e
	}
	keep := false
	defer func() {
		_ = output.Close()
		if !keep {
			_ = s.root.Remove(path)
		}
	}()
	progressive := "0"
	if options.Progressive {
		progressive = "1"
	}
	command := exec.CommandContext(ctx, "/usr/local/bin/unimich-profile-image", "/proc/self/fd/3", "/proc/self/fd/4", options.Colorspace, options.Format, strconv.FormatInt(options.Size, 10), strconv.FormatInt(options.Quality, 10), progressive)
	command.ExtraFiles = []*os.File{source, output}
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "VIPS_CONCURRENCY=1", "LD_LIBRARY_PATH=/usr/local/lib:/lib/x86_64-linux-gnu:/usr/lib/x86_64-linux-gnu", "FONTCONFIG_PATH=/etc/fonts"}
	var diagnostic profileProcessLog
	command.Stdout = io.Discard
	command.Stderr = &diagnostic
	if e = command.Run(); e != nil {
		if cancelled := ctx.Err(); cancelled != nil {
			return domain.StagedMedia{}, cancelled
		}
		return domain.StagedMedia{}, fmt.Errorf("profile image conversion failed: %w: %s", e, diagnostic.String())
	}
	stat, e := output.Stat()
	if e != nil {
		return domain.StagedMedia{}, e
	}
	if e = output.Close(); e != nil {
		return domain.StagedMedia{}, e
	}
	keep = true
	return domain.StagedMedia{Path: filepath.Join(s.location, path), Type: "PROFILE", Size: stat.Size()}, nil
}
