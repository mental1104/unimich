package storage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
)

// 同一轮可复用未变的姿态、轮廓和人工选择。场景由发布器重新聚类，独立更新。
func (r *researchReader) PortraitSources(ctx context.Context) (map[string]map[string]ports.PortraitFeature, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT p.owner,p.id,p.version,coalesce(r.scene,''),
 json_array(p.snow,p.portrait,cast(p.analysis AS TEXT),r.detail,f.snowLabel,f.portraitLabel,f.x,f.y,c.role,cast(c.points AS TEXT))
 FROM snapshot.photos p LEFT JOIN snapshot.reviews r USING(owner,id,version)
 LEFT JOIN feedback f USING(owner,id,version) LEFT JOIN review_choices c USING(owner,id,version)
 WHERE f.portraitLabel IN ('yes','example') OR ((p.portrait>=0.35 OR EXISTS (SELECT 1 FROM json_each(CASE WHEN json_valid(r.summary) THEN r.summary END,'$.objects') o WHERE json_extract(o.value,'$.classId')=0 AND json_extract(o.value,'$.score')>=0.5)) AND coalesce(f.portraitLabel,'')!='no') LIMIT 500001`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]ports.PortraitFeature{}
	for n := 0; rows.Next(); n++ {
		if n >= 500000 {
			return nil, errors.New("portrait index limit exceeded")
		}
		var owner string
		var input []byte
		var p ports.PortraitFeature
		if err := rows.Scan(&owner, &p.ID, &p.Version, &p.Scene, &input); err != nil {
			return nil, err
		}
		if out[owner] == nil {
			out[owner] = map[string]ports.PortraitFeature{}
		}
		p.Digest = fmt.Sprintf("%x", sha256.Sum256(input))
		out[owner][p.ID] = p
	}
	return out, rows.Err()
}

const portraitFile = "portrait-v3.json"

func (s *FramingIndex) LoadPortraits() (*ports.PortraitSnapshot, error) {
	if !filepath.IsAbs(s.root) {
		return nil, errors.New("invalid portrait directory")
	}
	b, err := os.ReadFile(filepath.Join(s.root, portraitFile))
	if errors.Is(err, os.ErrNotExist) {
		return &ports.PortraitSnapshot{}, nil
	}
	if err != nil {
		return nil, err
	}
	var v ports.PortraitSnapshot
	if json.Unmarshal(b, &v) != nil {
		return &ports.PortraitSnapshot{}, nil
	}
	return &v, nil
}
func (s *FramingIndex) PublishPortraits(v *ports.PortraitSnapshot) error {
	if !filepath.IsAbs(s.root) {
		return errors.New("invalid portrait directory")
	}
	f, err := os.CreateTemp(s.root, ".portrait-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(v)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(s.root, portraitFile))
}
