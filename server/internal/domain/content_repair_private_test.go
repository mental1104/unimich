package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestContentRepairAuthorizedSamples 仅由显式私有清单读取至多五十张授权原片，核验新旧身份及无损恢复。
// t 不输出路径、EXIF 或摘要；清单必须位于受保护诊断临时目录，普通测试不会读取真实照片。
func TestContentRepairAuthorizedSamples(t *testing.T) {
	input := os.Getenv("UNIMICH_CONTENT_REPAIR_INPUT")
	if input == "" {
		t.Skip("Authorized repair sample harness required")
	}
	if !strings.HasPrefix(input, "/tmp/content-failure-evidence-") || filepath.Base(input) != "sources.json" {
		t.Fatal("Private repair fixture required")
	}
	raw, err := os.ReadFile(input)
	if err != nil {
		t.Fatal("Repair fixture unavailable")
	}
	var paths []string
	if json.Unmarshal(raw, &paths) != nil || len(paths) == 0 || len(paths) > 50 {
		t.Fatal("Invalid repair fixture")
	}
	kinds := map[string]int{}
	for i, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			t.Fatalf("Sample %d unavailable", i)
		}
		data, err := io.ReadAll(io.LimitReader(file, backupImageLimit+1))
		_ = file.Close()
		if err != nil || len(data) > backupImageLimit {
			t.Fatalf("Sample %d read boundary failed", i)
		}
		evidence, err := InspectContent(data)
		if err != nil {
			if isBackupHEIF(data) {
				tracePrivateHEIF(t, data)
			}
			t.Fatalf("Sample %d inspection: %v", i, err)
		}
		restored, err := VerifyContentVersion(data, evidence)
		if err != nil || !bytes.Equal(restored, data) {
			t.Fatalf("Sample %d exact recovery failed", i)
		}
		stream, err := InspectContentStream(context.Background(), bytes.NewReader(data))
		if err != nil || stream.Fingerprint != evidence.Fingerprint || stream.Kind != evidence.Kind || !bytes.Equal(stream.FileSHA256, evidence.FileSHA256) {
			t.Fatalf("Sample %d stream policy differs", i)
		}
		if evidence.Format == "HEIC" {
			assertPrivateURIProtection(t, data, evidence.Fingerprint)
		}
		kinds[evidence.Kind]++
	}
	t.Logf("Verified %d authorized repair samples; kinds=%v", len(paths), kinds)
}

// assertPrivateURIProtection 在内存复制 data 并改变 URI 内部载荷，要求身份变化；原片不发生写入。
// t 仅接收通用断言；原指纹 fingerprint 只参与比较，不输出。无 URI 条目时直接结束。
func assertPrivateURIProtection(t *testing.T, data []byte, fingerprint string) {
	t.Helper()
	p := &heifParser{data: data}
	top := p.boxes(0, len(data))
	meta := p.single(top, "meta")
	reader, _, _ := p.full(meta, nil, nil)
	children := p.boxes(reader.pos, reader.end)
	items := p.items(p.single(children, "iinf"))
	media := []heifBox{}
	for _, box := range top {
		if box.kind == "mdat" {
			media = append(media, box)
		}
	}
	p.locations(p.single(children, "iloc"), items, media, p.optional(children, "idat"))
	for _, item := range items {
		if item.kind != "uri " {
			continue
		}
		for _, extent := range item.extents {
			changed := bytes.Clone(data)
			changed[extent.start] ^= 1
			other, err := InspectContent(changed)
			if err != nil || other.Fingerprint == fingerprint {
				t.Fatal("Protected URI payload identity collapsed")
			}
			return
		}
	}
}
