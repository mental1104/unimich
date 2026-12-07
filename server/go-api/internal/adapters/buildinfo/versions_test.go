package buildinfo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestManifestRequiresActualComponent 确认已验证文件才能发布版本，错误摘要/缺失文件不能借用其他组件的版本。
// 公共系统工具只读，清单写入测试目录；取消不缓存空结果，成功后缓存跟随当前API进程。
func TestManifestRequiresActualComponent(t *testing.T) {
	const publicFile = "/usr/bin/env"
	raw, e := os.ReadFile(publicFile)
	if e != nil {
		t.Skip("public system fixture unavailable")
	}
	hash := sha256.Sum256(raw)
	good := component{Version: "fixture-1", File: publicFile, SHA256: hex.EncodeToString(hash[:])}
	bad := good
	bad.SHA256 = strings.Repeat("0", 64)
	missing := good
	missing.File = "/usr/bin/fixture-missing-1970"
	m := manifest{FFmpeg: good, Libvips: bad, ExifTool: missing, ImageMagick: good}
	root := t.TempDir()
	bytes, e := json.Marshal(m)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "tool-versions.json"), bytes, 0600); e != nil {
		t.Fatal(e)
	}
	v := New(root)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := v.ReadServerVersions(ctx); got.FFmpeg != "" || v.loaded {
		t.Fatal("cancellation cached incomplete versions")
	}
	got := v.ReadServerVersions(context.Background())
	if got.FFmpeg != "fixture-1" || got.ImageMagick != "fixture-1" || got.Libvips != "" || got.ExifTool != "" {
		t.Fatalf("unverified component reported: %+v", got)
	}
	if e = os.Remove(filepath.Join(root, "tool-versions.json")); e != nil {
		t.Fatal(e)
	}
	if cached := v.ReadServerVersions(context.Background()); cached != got {
		t.Fatal("immutable process cache changed")
	}
}

// TestInvalidManifestUnavailable 证明缺失、损坏、超限清单和非系统路径均降为空版本，不读取业务文件充当工具。
func TestInvalidManifestUnavailable(t *testing.T) {
	for _, value := range []string{"{", strings.Repeat(" ", 65537), `{"ffmpeg":{"version":"bad","file":"/data/library/private","sha256":"0000000000000000000000000000000000000000000000000000000000000000"}}`} {
		root := t.TempDir()
		if e := os.WriteFile(filepath.Join(root, "tool-versions.json"), []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
		got := New(root).ReadServerVersions(context.Background())
		if got.FFmpeg != "" || got.Libvips != "" || got.ExifTool != "" || got.ImageMagick != "" {
			t.Fatal("invalid manifest reported versions")
		}
	}
	if got := New(t.TempDir()).ReadServerVersions(context.Background()); got.FFmpeg != "" {
		t.Fatal("missing manifest reported version")
	}
}
