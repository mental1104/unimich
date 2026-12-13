package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSceneProgress(t *testing.T) {
	s := SceneEvidenceFiles{Root: t.TempDir()}
	read := func() bool { return s.ReadSceneProgress(context.Background()).Available }
	if read() {
		t.Fatal("missing snapshots")
	}
	save := func(n int, dt time.Time, failed int) {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
		content := fmt.Sprintf(`{"version":1,"ownerId":%q,"generatedAt":%q,"groups":[{}],"progress":{"phase":"incremental","candidates":8,"finished":6,"failed":%d}}`, id, dt.Format(time.RFC3339Nano), failed)
		if err := os.WriteFile(filepath.Join(s.Root, id+".json"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	save(1, now, 2)
	save(2, now, 0)
	got := s.ReadSceneProgress(context.Background())
	if !got.Available || got.Successful != 10 || got.Failed != 2 || got.Candidates != 16 || got.Published != 2 {
		t.Fatal(got)
	}
	save(2, now, 7)
	if read() {
		t.Fatal("invalid progress")
	}
	save(2, now.Add(-time.Hour), 0)
	if read() {
		t.Fatal("mixed publications")
	}
}
