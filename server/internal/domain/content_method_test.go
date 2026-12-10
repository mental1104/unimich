package domain

import (
	"bytes"
	"context"
	"encoding/hex"
	"testing"
)

// TestRecordedFingerprintMethod 验证可解析图像的既有整文件身份不因新解析能力而自动升级。
// t 仅使用冻结合成夹具；未知版本、未知枚举和本体算法漂移必须拒绝。
func TestRecordedFingerprintMethod(t *testing.T) {
	data := contentPairs(t)[0][0]
	automatic, err := InspectContent(data)
	if err != nil || automatic.Kind != "image-body" {
		t.Fatal("Supported body fixture required")
	}
	whole, err := InspectContentStreamForMethod(context.Background(), bytes.NewReader(data), ContentWholeFileV1)
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := automatic.WithRecordedIdentity(whole.Kind, whole.Format, whole.Fingerprint)
	if err != nil || pinned.Kind != "whole-file" || len(pinned.Recovery) != 0 {
		t.Fatal("Recorded method changed")
	}
	restored, err := VerifyContentVersion(data, pinned)
	if err != nil || !bytes.Equal(restored, data) {
		t.Fatal("Recorded whole-file image could not be read")
	}
	if _, err = automatic.WithRecordedIdentity("image-body", automatic.Format, "different"); err == nil {
		t.Fatal("Image-body algorithm drift accepted")
	}
	for _, e := range []ContentEvidence{{Version: 999, Kind: "whole-file"}, {Version: 1, Kind: "automatic"}} {
		if _, err = e.Method(); err == nil {
			t.Fatal("Unknown recorded method accepted")
		}
	}
	if whole.Fingerprint != hex.EncodeToString(whole.FileSHA256) {
		t.Fatal("Whole-file method changed its meaning")
	}
}
