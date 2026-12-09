package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestContentAuthorizedSamples 仅在独占 harness 提供的临时目录验证授权真实样本及 API 回放使用的 EXIF 副本。
// 私人照片不进入仓库或日志；普通 go test 不读取任何用户文件。此测试不是 HTTP 端到端去重验收。
func TestContentAuthorizedSamples(t *testing.T) {
	folder := os.Getenv("UNIMICH_CONTENT_PRIVATE_SAMPLES")
	if folder == "" {
		t.Skip("Authorized private sample harness required")
	}
	if !strings.HasPrefix(folder, "/tmp/content-api-test-") || filepath.Clean(folder) != folder {
		t.Fatal("Owned private sample directory required")
	}
	raw, err := os.ReadFile(filepath.Join(folder, "fixtures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Samples []struct{ Format, File, SHA256, Variant string }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Samples) != 5 {
		t.Fatal("Five authorized formats required")
	}
	for _, sample := range fixture.Samples {
		// 匿名文件名来自本轮私人清单，不允许借测试配置读取其他目录。
		if filepath.Base(sample.File) != sample.File || sample.Variant != "" && filepath.Base(sample.Variant) != sample.Variant {
			t.Fatal("Invalid private sample name")
		}
		original, err := os.ReadFile(filepath.Join(folder, sample.File))
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(original)
		if hex.EncodeToString(digest[:]) != sample.SHA256 {
			t.Fatal("Private sample changed")
		}
		evidence, err := InspectContent(original)
		if err != nil {
			if sample.Format == "heic" {
				tracePrivateHEIF(t, original)
			}
			t.Fatalf("%s original: %v", sample.Format, err)
		}
		if sample.Variant == "" {
			if evidence.Kind != "whole-file" {
				t.Fatalf("Unexpected fallback: %s", sample.Format)
			}
			continue
		}
		modified, err := os.ReadFile(filepath.Join(folder, sample.Variant))
		if err != nil {
			t.Fatal(err)
		}
		version, err := InspectContent(modified)
		if err != nil {
			t.Fatalf("%s modified: %v", sample.Format, err)
		}
		if evidence.Kind != "image-body" || evidence.Fingerprint != version.Fingerprint || bytes.Equal(evidence.FileSHA256, version.FileSHA256) {
			t.Fatalf("EXIF identity mismatch: %s", sample.Format)
		}
		restored, err := VerifyContentVersion(original, version)
		if err != nil || !bytes.Equal(restored, modified) {
			t.Fatalf("Private version recovery failed: %s %v", sample.Format, err)
		}
	}
}

// tracePrivateHEIF 仅在私人格式验收失败时定位 source 的严格拒绝代码行，不输出输入字节或 EXIF。
// t 接收函数名和行号；该诊断不修改生产解析器或其兼容错误文本。
func tracePrivateHEIF(t *testing.T, source []byte) {
	t.Helper()
	defer func() {
		if recover() == nil {
			return
		}
		pcs := make([]uintptr, 20)
		count := runtime.Callers(1, pcs)
		frames := runtime.CallersFrames(pcs[:count])
		for {
			frame, more := frames.Next()
			if strings.Contains(frame.Function, "heif") || strings.Contains(frame.Function, "heifParser") {
				t.Logf("Strict HEIF rejection: %s:%d", frame.Function, frame.Line)
			}
			if !more {
				break
			}
		}
	}()
	_, _ = (&heifParser{data: source}).inspect()
}
