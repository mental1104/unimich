package application

import (
	"github.com/mental1104/immich/server/internal/ports"
	"reflect"
	"testing"
)

// TestWorkerSidecarPOSIXPaths 的 t 比较冻结原 MetadataService.getSidecarCandidates 实际输出，保留重复与空路径。
func TestWorkerSidecarPOSIXPaths(t *testing.T) {
	for _, f := range []struct {
		path string
		want []string
	}{
		{"/x/photo.jpg/", []string{"/x/photo.jpg/.xmp", "/x/photo.xmp"}},
		{"..", []string{"...xmp", "...xmp"}},
		{".profile", []string{".profile.xmp", ".profile.xmp"}},
		{"a..", []string{"a...xmp", "a..xmp"}},
		{"/", []string{"/.xmp", "/.xmp"}},
		{"", []string{".xmp", "..xmp"}},
		{`a\b.jpg`, []string{`a\b.jpg.xmp`, `a\b.xmp`}},
	} {
		t.Run(f.path, func(t *testing.T) {
			actual, previous := workerSidecarCandidates(ports.WorkerSidecarAsset{OriginalPath: f.path})
			if previous != nil || !reflect.DeepEqual(actual, f.want) {
				t.Fatalf("Candidate mismatch: %v %v want %v", actual, previous, f.want)
			}
		})
	}
}
