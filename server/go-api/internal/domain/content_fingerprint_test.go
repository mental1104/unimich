package domain

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
)

// contentPairs 从现有独立冻结夹具读取原片与仅元数据变化的版本；t 接收解析失败，返回新缓冲区。
func contentPairs(t *testing.T) [][2][]byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/backup-image.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct{ Source, Restored, Error string }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	var result [][2][]byte
	for _, sample := range fixture.Cases {
		if sample.Error != "" || sample.Restored == "" {
			continue
		}
		a, err := base64.StdEncoding.DecodeString(sample.Source)
		if err != nil {
			t.Fatal(err)
		}
		b, err := base64.StdEncoding.DecodeString(sample.Restored)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, [2][]byte{a, b})
	}
	if len(result) < 3 {
		t.Fatal("Missing independent content fixtures")
	}
	return result
}

// TestContentMetadataVersions 验证已有 JPEG/PNG/HEIC 冻结版本本体相同、原文件身份独立且可逐字节恢复。
func TestContentMetadataVersions(t *testing.T) {
	formats := map[string]bool{}
	for _, pair := range contentPairs(t) {
		a, err := InspectContent(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		b, err := InspectContent(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if a.Kind != "image-body" || a.Fingerprint != b.Fingerprint {
			t.Fatalf("Metadata changed body identity: %s", a.Format)
		}
		if !bytes.Equal(pair[0], pair[1]) && bytes.Equal(a.FileSHA256, b.FileSHA256) {
			t.Fatal("Full-file identities collapsed")
		}
		restored, err := VerifyContentVersion(pair[0], b)
		if err != nil || !bytes.Equal(restored, pair[1]) {
			t.Fatalf("Version was not restored: %s %v", a.Format, err)
		}
		formats[a.Format] = true
	}
	if !formats["JPEG"] || !formats["PNG"] || !formats["HEIC"] {
		t.Fatalf("Incomplete format coverage: %v", formats)
	}
}

// TestContentRenderingProtected 在 JPEG 中插入不同 ICC/Adobe/未知 APP 段；这些变更不能只按裸扫描数据判同。
func TestContentRenderingProtected(t *testing.T) {
	var jpeg []byte
	for _, pair := range contentPairs(t) {
		if BackupImageExtension(pair[0]) == "jpg" {
			jpeg = pair[0]
			break
		}
	}
	for _, marker := range []byte{0xe2, 0xee, 0xed} {
		left := append([]byte{0xff, 0xd8, 0xff, marker, 0, 5, 'a', 'b', 'c'}, jpeg[2:]...)
		right := bytes.Clone(left)
		right[8] = 'd'
		a, err := InspectContent(left)
		if err != nil {
			t.Fatal(err)
		}
		b, err := InspectContent(right)
		if err != nil {
			t.Fatal(err)
		}
		if a.Fingerprint == b.Fingerprint {
			t.Fatalf("Rendering marker ignored: %x", marker)
		}
	}
}

// TestContentWholeFile 验证未知格式只按完整字节判重，并且伪造完整 SHA-256 无法通过恢复验证。
func TestContentWholeFile(t *testing.T) {
	data := []byte("synthetic video or raw")
	evidence, err := InspectContent(data)
	if err != nil || evidence.Kind != "whole-file" || evidence.Recovery != nil {
		t.Fatalf("Unexpected fallback: %v", err)
	}
	if _, err = VerifyContentVersion(data, evidence); err != nil {
		t.Fatal(err)
	}
	if _, err = VerifyContentVersion([]byte("different content"), evidence); err == nil {
		t.Fatal("Changed body accepted")
	}
	forged := evidence
	forged.FileSHA1 = bytes.Repeat([]byte{0}, 20)
	if _, err = VerifyContentVersion(data, forged); err == nil {
		t.Fatal("Incorrect API checksum accepted")
	}
	forged = evidence
	forged.Fingerprint = "incorrect-body-key"
	if _, err = VerifyContentVersion(data, forged); err == nil {
		t.Fatal("Incorrect body identity accepted")
	}
	evidence.Version++
	if _, err = VerifyContentVersion(data, evidence); err == nil {
		t.Fatal("Unknown policy accepted")
	}
}

// TestContentMalformedImage 验证已识别但损坏的图像不能当作成功索引，也不能把空文件纳入内容表。
func TestContentMalformedImage(t *testing.T) {
	for _, data := range [][]byte{nil, {0xff, 0xd8, 0xff, 0xe1, 0, 255}, {137, 80, 78, 71, 13, 10, 26, 10}} {
		if _, err := InspectContent(data); err == nil {
			t.Fatal("Malformed content indexed")
		}
	}
}
