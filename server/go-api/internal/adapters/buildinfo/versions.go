// Package buildinfo 核验镜像中不可变的原生构建依赖，不读取业务数据库或远端运行时。
package buildinfo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// component 将公开版本限定到同一组件的实际文件摘要；构建器负责核对冻结来源与层内文件一致。
type component struct {
	Version string `json:"version"`
	File    string `json:"file"`
	SHA256  string `json:"sha256"`
}

// manifest 按固定组件建模，避免把任意清单键或构建元数据注入API响应。
type manifest struct {
	FFmpeg      component `json:"ffmpeg"`
	Libvips     component `json:"libvips"`
	ExifTool    component `json:"exiftool"`
	ImageMagick component `json:"imagemagick"`
}

// Versions 延迟读取一次镜像公开清单并核验文件；缓存随API进程销毁，互斥保证并发首次请求不重复扫描。
type Versions struct {
	path     string
	mu       sync.Mutex
	loaded   bool
	versions domain.ServerToolVersions
}

// New 将buildFolder解析为本镜像清单位置；不在启动时扫描原生依赖，也不增加启动外部依赖。
func New(buildFolder string) *Versions {
	return &Versions{path: filepath.Join(buildFolder, "tool-versions.json")}
}

// verifiedVersion 验证ctx内entry的受限系统路径及SHA256；缺失/损坏返回空值，不回显路径或文件内容。
func verifiedVersion(ctx context.Context, entry component) string {
	if ctx.Err() != nil || entry.Version == "" || len(entry.SHA256) != 64 {
		return ""
	}
	expected, e := hex.DecodeString(entry.SHA256)
	if e != nil {
		return ""
	}
	clean := filepath.Clean(entry.File)
	if clean != entry.File || !filepath.IsAbs(clean) || !(strings.HasPrefix(clean, "/usr/") || strings.HasPrefix(clean, "/lib/")) {
		return ""
	}
	file, e := os.Open(clean)
	if e != nil {
		return ""
	}
	defer file.Close()
	info, e := file.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return ""
	}
	hash := sha256.New()
	if _, e = io.Copy(hash, file); e != nil || ctx.Err() != nil {
		return ""
	}
	if hex.EncodeToString(hash.Sum(nil)) != hex.EncodeToString(expected) {
		return ""
	}
	return entry.Version
}

// ReadServerVersions 在ctx下只核验本镜像系统文件；取消不缓存部分结果，清单或组件缺失按原版本查询降为空值。
func (v *Versions) ReadServerVersions(ctx context.Context) domain.ServerToolVersions {
	v.mu.Lock()
	defer v.mu.Unlock()
	if ctx.Err() != nil {
		return domain.ServerToolVersions{}
	}
	if v.loaded {
		return v.versions
	}
	var data manifest
	if file, e := os.Open(v.path); e == nil {
		defer file.Close()
		raw, e := io.ReadAll(io.LimitReader(file, 65537))
		if e == nil && len(raw) <= 65536 && json.Unmarshal(raw, &data) == nil {
			v.versions = domain.ServerToolVersions{FFmpeg: verifiedVersion(ctx, data.FFmpeg), Libvips: verifiedVersion(ctx, data.Libvips), ExifTool: verifiedVersion(ctx, data.ExifTool), ImageMagick: verifiedVersion(ctx, data.ImageMagick)}
		}
	}
	if ctx.Err() != nil {
		v.versions = domain.ServerToolVersions{}
		return v.versions
	}
	v.loaded = true
	return v.versions
}
