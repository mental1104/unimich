package storage

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 各账号清单独立原子发布。跨轮、残缺或过期时不报告全库完成。
func (s *SceneEvidenceFiles) ReadSceneProgress(ctx context.Context) domain.SceneProgress {
	var out, missing domain.SceneProgress
	if s.Root == "" {
		return missing
	}
	files, err := os.ReadDir(s.Root)
	if err != nil {
		return missing
	}
	var newest time.Time
	for _, entry := range files {
		owner, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !domain.ValidSceneUUID(owner) {
			continue
		}
		if ctx.Err() != nil || !entry.Type().IsRegular() {
			return missing
		}
		file, err := os.Open(filepath.Join(s.Root, entry.Name()))
		if err != nil {
			return missing
		}
		body, err := io.ReadAll(io.LimitReader(file, (32<<20)+1))
		file.Close()
		var snapshot struct {
			Version     int
			OwnerID     string
			GeneratedAt time.Time
			Groups      []struct{}
			Progress    struct {
				Phase                        string
				Candidates, Finished, Failed *int64
			}
		}
		if err != nil || len(body) > 32<<20 || json.Unmarshal(body, &snapshot) != nil || snapshot.Version != 1 || snapshot.OwnerID != owner || snapshot.Groups == nil || snapshot.GeneratedAt.IsZero() {
			return missing
		}
		p := snapshot.Progress
		if p.Phase == "" || out.Phase != "" && p.Phase != out.Phase || p.Candidates == nil || p.Finished == nil || p.Failed == nil || *p.Failed < 0 || *p.Finished < *p.Failed || *p.Candidates < *p.Finished || *p.Candidates > 1<<40 {
			return missing
		}
		out.Phase = p.Phase
		if out.GeneratedAt.IsZero() || snapshot.GeneratedAt.Before(out.GeneratedAt) {
			out.GeneratedAt = snapshot.GeneratedAt
		}
		if snapshot.GeneratedAt.After(newest) {
			newest = snapshot.GeneratedAt
		}
		out.Candidates += *p.Candidates
		// 协调器失败后也设置 done。
		out.Successful += *p.Finished - *p.Failed
		out.Failed += *p.Failed
		out.Published += len(snapshot.Groups)
	}
	if newest.IsZero() || newest.Sub(out.GeneratedAt) > 10*time.Second || time.Until(newest) > time.Minute {
		return missing
	}
	out.Available = true
	return out
}
