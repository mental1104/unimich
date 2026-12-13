package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"reflect"
	"testing"
)

type echoFiles struct {
	ports.WorkerLibraryFiles
	before, after string
	calls         int
	hash          []byte
	err           error
}

func (f *echoFiles) StatWorkerLibrary(context.Context, string, bool, bool) (ports.WorkerLibraryStat, error) {
	sig := f.before
	if f.calls > 0 {
		sig = f.after
	}
	f.calls++
	return ports.WorkerLibraryStat{IsFile: true, Signature: sig}, nil
}
func (f *echoFiles) RealWorkerLibraryPath(_ context.Context, p string) (string, error) { return p, nil }
func (f *echoFiles) HashWorkerLibrary(context.Context, string) ([]byte, error)         { return f.hash, f.err }

func TestWatchRefreshRequiresStablePublishedBytes(t *testing.T) {
	sum := make([]byte, 20)
	for _, tc := range []struct {
		name, before, after string
		hash                []byte
		err                 error
		skip                bool
	}{
		{"verified", "published", "published", sum, nil, true},
		{"same size replacement", "other", "other", sum, nil, false},
		{"changed during hash", "published", "other", sum, nil, false},
		{"changed bytes", "published", "published", append([]byte{1}, sum[1:]...), nil, false},
		{"read failure", "published", "published", nil, errors.New("read"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := WorkerLibrary{files: &echoFiles{before: tc.before, after: tc.after, hash: tc.hash, err: tc.err}}
			ids, labels := s.libraryWatchRefresh(t.Context(), []ports.LibraryWatchAsset{
				{ID: "existing", Path: "/a", Signature: "published", Checksum: sum},
				{ID: "legacy", Path: "/b", Checksum: sum},
			}, []string{"/a", "/b", "/c"})
			want := []string{"existing", "legacy"}
			source := "external"
			if tc.skip {
				want = want[1:]
				source = "internal"
			}
			if !reflect.DeepEqual(ids, want) || labels["/a"] != source || labels["/b"] != "external" || labels["/c"] != "first" {
				t.Fatal(ids, labels)
			}
		})
	}
}
func TestWatchSourceLabels(t *testing.T) {
	jobs := []ports.QueuedJob{{Name: "LibrarySyncFiles", Data: []byte(`{"paths":["/a/file.png","/b/file.png","/c/file.png"],"directoryWatch":{}}`), LibrarySources: []string{"internal", "external", "/private"}}, {Name: "LibrarySyncFiles", Data: []byte(`{"paths":["/new.png"]}`)}}
	result, err := resolveActiveFiles(t.Context(), "library", jobs, nil)
	if err != nil || len(result.Files) != 4 {
		t.Fatal(result, err)
	}
	for i, want := range []string{"internal", "external", "watch", "scan"} {
		if result.Files[i].Source != want {
			t.Fatal(result)
		}
	}
}
