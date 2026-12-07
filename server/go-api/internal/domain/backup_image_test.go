package domain

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
)

// TestBackupSelfRecovery 验证三种冻结合成手机版本均可生成配方并无损还原，输入缓冲区不被改写。
func TestBackupSelfRecovery(t *testing.T) {
	raw, err := os.ReadFile("testdata/backup-image.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		HTTP []struct{ Format, Phone string }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.HTTP) != 3 {
		t.Fatal("Incomplete self-recovery fixtures")
	}
	for _, sample := range fixture.HTTP {
		t.Run(sample.Format, func(t *testing.T) {
			original, err := base64.StdEncoding.DecodeString(sample.Phone)
			if err != nil {
				t.Fatal(err)
			}
			before := bytes.Clone(original)
			recipe, err := CreateBackupSelfRecovery(original)
			if err != nil {
				t.Fatal(err)
			}
			restored, err := RestoreBackupImage(original, recipe)
			if err != nil || !bytes.Equal(restored, before) || !bytes.Equal(original, before) {
				t.Fatalf("Self-recovery changed bytes: %v", err)
			}
		})
	}
}

// TestBackupImageFrozenReference 比较冻结原实现生成的JPEG/PNG/HEIC字节与确定性安全错误，不使用私人媒体。
func TestBackupImageFrozenReference(t *testing.T) {
	raw, err := os.ReadFile("testdata/backup-image.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct{ Label, Source, Recipe, Restored, Extension, Error string }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) < 18 {
		t.Fatal("Incomplete frozen recovery fixtures")
	}
	for _, sample := range fixture.Cases {
		t.Run(sample.Label, func(t *testing.T) {
			source, err := base64.StdEncoding.DecodeString(sample.Source)
			if err != nil {
				t.Fatal(err)
			}
			recipe, err := base64.StdEncoding.DecodeString(sample.Recipe)
			if err != nil {
				t.Fatal(err)
			}
			before := append([]byte{}, source...)
			restored, err := RestoreBackupImage(source, recipe)
			if sample.Error != "" {
				if err == nil || err.Error() != sample.Error {
					t.Fatalf("Recovery error mismatch: got %v expected %s", err, sample.Error)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				expected, _ := base64.StdEncoding.DecodeString(sample.Restored)
				if !bytes.Equal(restored, expected) {
					t.Fatal("Recovered original bytes differ")
				}
			}
			if !bytes.Equal(source, before) {
				t.Fatal("Recovery modified source bytes")
			}
			if BackupImageExtension(source) != sample.Extension {
				t.Fatal("Recovered format differs")
			}
		})
	}
}
