package metadata

import (
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/capture"
)

// 通过独立子进程覆盖协议中断、超限和超时。文件内容只用于选择合成响应。
func stubCaptureReader(t *testing.T) *CaptureReader {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "reader")
	const script = `#!/bin/sh
while IFS= read -r arg; do
    case "$arg" in
        /*) path="$arg" ;;
        -execute*)
            seq=${arg#-execute}
            kind=JPEG
            extra=''
            case "${path##*/}" in
                stall.jpg) exec sleep 10 ;;
                broken.jpg) echo 'broken'; echo "{ready$seq}"; continue ;;
                eof.jpg) exit 1 ;;
                large.jpg) head -c 90000 /dev/zero; exit 1 ;;
                stale.jpg) seq=0 ;;
                error.jpg) extra=',"ExifTool:Error":"hidden text"' ;;
                foreign.jpg) path=other ;;
                sidecar.jpg) kind=XMP ;;
                extended.webp) kind='Extended WEBP'; extra=',"File:FileTypeExtension":"webp"' ;;
                stderr.jpg) head -c 1000000 /dev/zero >&2 ;;
                changed.jpg) echo changed >> "$path" ;;
                swapped.jpg) cp -p "$path" "$path.tmp" && mv "$path.tmp" "$path" ;;
            esac
            printf '[{"SourceFile":"%s","File:FileType":"%s","IFD0:Make":"Apple","Apple:AFStable":"No"%s}]\n{ready%s}\n' "$path" "$kind" "$extra" "$seq"
            ;;
    esac
done
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := NewCaptureReader(binary)
	t.Cleanup(func() { r.Close() })
	return r
}

func captureSource(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCaptureReaderProtocol(t *testing.T) {
	r := stubCaptureReader(t)
	good := captureSource(t, "safe test.jpg")
	read := func(path string) {
		t.Helper()
		raw, err := r.Read(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		v, err := capture.Parse(raw)
		if err != nil || v.AFStable == nil || *v.AFStable {
			t.Fatalf("invalid snapshot: %+v %v", v, err)
		}
	}
	read(good)
	first := r.cmd
	read(captureSource(t, "stderr.jpg"))
	read(captureSource(t, "extended.webp"))
	if r.cmd != first {
		t.Fatal("process was not reused")
	}
	for _, name := range []string{"broken", "stale", "foreign", "eof", "large", "sidecar", "error", "changed", "swapped"} {
		t.Run(name, func(t *testing.T) {
			old := r.cmd
			path := captureSource(t, name+".jpg")
			raw, err := r.Read(t.Context(), path)
			if err == nil || raw != nil || strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "hidden text") {
				t.Fatalf("invalid response accepted or private error propagated")
			}
			read(good)
			if name != "changed" && name != "swapped" && r.cmd == old {
				t.Fatal("broken process retained")
			}
		})
	}
	if r.Close() != nil || r.Close() != nil {
		t.Fatal("repeated close failed")
	}
	if _, err := r.Read(t.Context(), good); err == nil {
		t.Fatal("reader reopened after Close")
	}
}

func TestCaptureReaderCancellationAndSource(t *testing.T) {
	r := stubCaptureReader(t)
	for _, p := range []string{"", "relative", "/a\n-execute", "/a\rb", "/a\x00", t.TempDir()} {
		if _, err := r.Read(t.Context(), p); err == nil || r.cmd != nil {
			t.Fatal("invalid source reached tool")
		}
	}
	good := captureSource(t, "good.jpg")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Read(ctx, good); !errors.Is(err, context.Canceled) || r.cmd != nil {
		t.Fatal("canceled read started")
	}
	stalled := captureSource(t, "stall.jpg")
	ctx, cancel = context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.Read(ctx, stalled)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second || r.cmd != nil || r.seq != 1 {
		t.Fatalf("tool not canceled promptly: %v", err)
	}
	if _, err = r.Read(t.Context(), good); err != nil {
		t.Fatal(err)
	}
}

// 可选真实工具验收只操作临时目录中的合成 JPEG。复用同一进程读两张，第二张无拍摄信息。
func TestCaptureReaderExifTool(t *testing.T) {
	binary := os.Getenv("UNIMICH_CAPTURE_EXIFTOOL")
	if binary == "" {
		t.Skip("set UNIMICH_CAPTURE_EXIFTOOL to run ExifTool smoke test")
	}
	writeJPEG := func(name string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = jpeg.Encode(f, image.NewGray(image.Rect(0, 0, 24, 16)), nil); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a, b := writeJPEG("示例 1.jpg"), writeJPEG("sample 2.jpg")
	if err := exec.Command(binary, "-config", "", "-overwrite_original", "-EXIF:Make=Apple", "-EXIF:WhiteBalance=Auto", "-EXIF:ExposureCompensation=1/3", "-EXIF:ExifImageWidth=24", "-EXIF:ExifImageHeight=16", "-EXIF:SubjectArea=8 9 3 4", a).Run(); err != nil {
		t.Fatal(err)
	}
	r := NewCaptureReader(binary)
	defer r.Close()
	raw, err := r.Read(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	p := r.cmd
	got, err := capture.Parse(raw)
	if err != nil || got.WBMode == nil || *got.WBMode != "auto" || got.CompensationEV == nil || *got.CompensationEV != 1.0/3 || len(got.Regions) != 1 || got.Regions[0].Kind != "subject" {
		t.Fatalf("first result: %+v (%v)", got, err)
	}
	raw, err = r.Read(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	got, err = capture.Parse(raw)
	if err != nil || got.WhiteBalance() != nil || got.CompensationEV != nil || got.Regions != nil || p != r.cmd {
		t.Fatalf("second result: %+v (%v)", got, err)
	}
}
