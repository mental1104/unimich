package photoedit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestPhotoEditWorkspaceRootIsolation 在真实临时目录验证双向重叠、相邻前缀及符号链接解析；不接触数据库或图库。
func TestPhotoEditWorkspaceRootIsolation(t *testing.T) {
	base := t.TempDir()
	media, work := filepath.Join(base, "media"), filepath.Join(base, "media-workbench")
	for _, directory := range []string{media, work, filepath.Join(media, "child"), filepath.Join(work, "child")} {
		if e := os.MkdirAll(directory, 0700); e != nil {
			t.Fatal(e)
		}
	}
	alias := filepath.Join(base, "media-alias")
	if e := os.Symlink(media, alias); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(base, "file")
	if e := os.WriteFile(file, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	cases := []struct {
		name, root string
		protected  []string
		message    string
	}{
		{"empty", "", nil, "Configure an absolute IMMICH_PHOTO_EDIT_DIR"},
		{"relative", "relative", nil, "Configure an absolute IMMICH_PHOTO_EDIT_DIR"},
		{"missing", filepath.Join(base, "missing"), nil, "Photo edit storage directory is unavailable"},
		{"regular-file", file, nil, "Photo edit storage directory is unavailable"},
		{"sibling-prefix", work, []string{media}, ""},
		{"identical", media, []string{media}, "Photo edit storage must be separate from Immich media and import paths"},
		{"inside-media", filepath.Join(media, "child"), []string{media}, "Photo edit storage must be separate from Immich media and import paths"},
		{"contains-import", work, []string{filepath.Join(work, "child")}, "Photo edit storage must be separate from Immich media and import paths"},
		{"missing-import-child", work, []string{filepath.Join(work, "not-created")}, "Photo edit storage must be separate from Immich media and import paths"},
		{"root-alias", alias, []string{media}, "Photo edit storage must be separate from Immich media and import paths"},
		{"import-alias", media, []string{alias}, "Photo edit storage must be separate from Immich media and import paths"},
		{"missing-disjoint", work, []string{filepath.Join(base, "missing-import")}, ""},
	}
	for _, sample := range cases {
		// 每例独立核对原目录拒绝消息，避免只检查“发生了任意错误”。
		t.Run(sample.name, func(t *testing.T) {
			e := (&Files{Root: sample.root}).ValidateRoot(context.Background(), sample.protected)
			if sample.message == "" {
				if e != nil {
					t.Fatal(e)
				}
				return
			}
			var fault *domain.Fault
			if !errors.As(e, &fault) || fault.Kind != domain.Unavailable || fault.Message != sample.message {
				t.Fatalf("root rejection differed: %v", e)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := (&Files{Root: work}).ValidateRoot(ctx, []string{media}); !errors.Is(e, context.Canceled) {
		t.Fatalf("cancellation lost: %v", e)
	}
}

// nativeImageReference 只读取冻结原服务的合成参照字段，不由待测实现生成期望像素或统计。
type nativeImageReference struct {
	Kind  string `json:"kind"`
	Cases []struct {
		Name        string                    `json:"name"`
		InputSHA256 string                    `json:"inputSHA256"`
		Metadata    domain.PhotoEditImageInfo `json:"metadata"`
		Preview     struct {
			SHA256 string `json:"sha256"`
		} `json:"preview"`
		Histogram domain.PhotoEditHistogram `json:"histogram"`
	} `json:"cases"`
}

// TestPhotoEditWorkspaceNative 经Go适配器实际传递FD，验证独立解码器、完整原字节、预览、统计、碰撞及失败回收。
// 仅显式设置合成参照目录时执行；离线镜像执行器必须把任何skip视为未验证，不能计作本专项通过。
func TestPhotoEditWorkspaceNative(t *testing.T) {
	goldens := os.Getenv("UNIMICH_PHOTO_EDIT_NATIVE_GOLDENS")
	if goldens == "" {
		t.Skip("explicit synthetic native image reference required")
	}
	if !filepath.IsAbs(goldens) {
		t.Fatal("absolute native reference required")
	}
	if _, e := os.Stat("/usr/local/bin/unimich-photo-edit-image"); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(goldens, "manifest.json"))
	if e != nil {
		t.Fatal(e)
	}
	var reference nativeImageReference
	if e = json.Unmarshal(raw, &reference); e != nil {
		t.Fatal(e)
	}
	if reference.Kind != "original_photo_edit_image_artifacts" || len(reference.Cases) < 30 {
		t.Fatal("incomplete source reference")
	}
	root := t.TempDir()
	files := &Files{Root: root}
	// 检查本进程的专用临时输入均被回收；该测试仅在离线专用容器执行。
	t.Cleanup(func() {
		leftovers, e := filepath.Glob(filepath.Join(os.TempDir(), "unimich-photo-edit-input-*"))
		if e != nil || len(leftovers) != 0 {
			t.Errorf("native input temporary files retained: %v", e)
		}
	})
	const owner = "e7307d40-f63a-4fd1-9cd4-ae22cb215b2d"
	accepted := 0
	for index, sample := range reference.Cases {
		// 使用冻结原服务字节和统计，逐项验证Go真实FD接线，不由本实现生成期望。
		t.Run(sample.Name, func(t *testing.T) {
			input, e := os.ReadFile(filepath.Join(goldens, "inputs", sample.Name))
			if e != nil {
				t.Fatal(e)
			}
			if digest(input) != sample.InputSHA256 {
				t.Fatal("reference input drift")
			}
			info, e := files.InspectImage(context.Background(), input)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(info, sample.Metadata) {
				t.Fatalf("metadata differs: got=%+v want=%+v", info, sample.Metadata)
			}
			if !info.UploadAccepted {
				return
			}
			accepted++
			extension := map[string]string{"jpeg": "jpg", "png": "png", "webp": "webp", "tiff": "tiff", "heif": "heic"}[info.Format]
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", index+1)
			if e = files.SaveUpload(context.Background(), owner, id, extension, input); e != nil {
				t.Fatal(e)
			}
			image, e := os.ReadFile(filepath.Join(root, owner, id, "image."+extension))
			if e != nil {
				t.Fatal(e)
			}
			if digest(image) != sample.InputSHA256 {
				t.Fatal("uploaded original bytes changed")
			}
			preview, e := os.ReadFile(filepath.Join(root, owner, id, "preview.jpg"))
			if e != nil {
				t.Fatal(e)
			}
			if digest(preview) != sample.Preview.SHA256 {
				t.Fatal("preview encoded bytes differ from original service")
			}
			measurement, e := files.Measure(context.Background(), owner, id, "preview.jpg")
			if e != nil {
				t.Fatal(e)
			}
			if measurement != sample.Histogram {
				t.Fatalf("histogram differs: %+v", measurement)
			}
			// ID碰撞不应删除或覆盖历史；第二次调用即使内容损坏也必须保留现有原字节。
			if e = files.SaveUpload(context.Background(), owner, id, extension, []byte("invalid")); e == nil {
				t.Fatal("existing version overwritten")
			}
			preserved, e := os.ReadFile(filepath.Join(root, owner, id, "image."+extension))
			if e != nil || digest(preserved) != sample.InputSHA256 {
				t.Fatal("collision damaged existing upload")
			}
			for _, directory := range []string{filepath.Join(root, owner), filepath.Join(root, owner, id)} {
				stat, e := os.Stat(directory)
				if e != nil || stat.Mode().Perm() != 0700 {
					t.Fatal("private directory permissions differ")
				}
			}
			stat, e := os.Stat(filepath.Join(root, owner, id, "image."+extension))
			if e != nil || stat.Mode().Perm() != 0600 {
				t.Fatal("uploaded image permissions differ")
			}
		})
	}
	if accepted < 20 {
		t.Fatal("insufficient positive upload fixtures")
	}
	const failed = "bf9dff1b-e5a4-4203-bcd0-119317f251b6"
	if e = files.SaveUpload(context.Background(), owner, failed, "jpg", []byte("corrupt")); e == nil {
		t.Fatal("corrupt upload accepted")
	}
	if _, e = os.Stat(filepath.Join(root, owner, failed)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("failed version directory retained")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e = files.SaveUpload(ctx, owner, failed, "jpg", []byte("corrupt")); !errors.Is(e, context.Canceled) {
		t.Fatalf("cancelled operation differs: %v", e)
	}
	if _, e = os.Stat(filepath.Join(root, owner, failed)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("cancelled version directory created")
	}
	// 非法身份或指向工作台外的用户目录不得造成越界写入；外部哨兵文件始终保持原字节。
	outside := t.TempDir()
	sentinel := filepath.Join(outside, "sentinel")
	if e = os.WriteFile(sentinel, []byte("preserved"), 0600); e != nil {
		t.Fatal(e)
	}
	const linkedOwner = "e2bfd8cd-8125-48a1-828c-898283f2e7d0"
	if e = os.Symlink(outside, filepath.Join(root, linkedOwner)); e != nil {
		t.Fatal(e)
	}
	for _, invalidOwner := range []string{"../outside", linkedOwner} {
		if e = files.SaveUpload(context.Background(), invalidOwner, failed, "jpg", []byte("corrupt")); e == nil {
			t.Fatal("outside workspace write accepted")
		}
	}
	if _, e = os.Stat(filepath.Join(outside, failed)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("outside directory modified")
	}
	preserved, e := os.ReadFile(sentinel)
	if e != nil || string(preserved) != "preserved" {
		t.Fatal("outside sentinel changed")
	}
}

// digest 返回只读input的SHA-256十六进制值，不修改像素或规范化编码差异。
func digest(input []byte) string { sum := sha256.Sum256(input); return hex.EncodeToString(sum[:]) }
