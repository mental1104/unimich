package main

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"sort"

	"github.com/mental1104/immich/server/internal/ports"
)

const reviewSchema = `CREATE TABLE reviews(
 id TEXT PRIMARY KEY,owner TEXT NOT NULL,version TEXT NOT NULL,stamp INTEGER NOT NULL,
 role TEXT NOT NULL,light TEXT NOT NULL,scene TEXT NOT NULL,summary TEXT NOT NULL,detail TEXT NOT NULL)`
const reviewIndexes = `CREATE INDEX review_order ON reviews(owner,stamp DESC,id);
CREATE INDEX review_role ON reviews(owner,role,stamp DESC,id);
CREATE INDEX review_light ON reviews(owner,light,stamp DESC,id);
CREATE INDEX review_scene ON reviews(owner,scene DESC,stamp DESC,id) WHERE scene<>''`

type reviewRecord struct {
	Role, Light, Summary, Detail string
	Signature                    []byte
	Aspect                       float64
}

func reviewRoot() string {
	if localNAS {
		return root
	}
	return "."
}

// 大图层按内容寻址。写入成功后才更新检查点，旧快照读者仍能打开旧详情。
func writeDetail(dir string, detail []byte) (string, error) {
	key := digest(string(detail))
	folder := filepath.Join(dir, "reviews", key[:2])
	if err := os.MkdirAll(folder, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(folder, ".layer-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(detail)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	return key, os.Rename(file.Name(), filepath.Join(folder, key+".json"))
}

func acceptPhoto(a *asset, line []byte, dir string) ([]detection, bool, error) {
	var frame struct {
		Width, Height int
		Review        ports.PhotoReview
		Signature     string
	}
	if json.Unmarshal(line, &frame) != nil || !ports.ValidatePhotoReview(&frame.Review, true) {
		return nil, false, nil
	}
	signature, err := hex.DecodeString(frame.Signature)
	if err != nil || (len(signature) != 0 && len(signature) != 35) {
		return nil, false, nil
	}
	next := *a
	points, ok := applyPhoto(&next, line)
	if !ok {
		return nil, false, nil
	}
	r := frame.Review
	detail, err := json.Marshal(r)
	if err != nil {
		return nil, false, err
	}
	summary, err := json.Marshal(r.Summary())
	if err != nil {
		return nil, false, err
	}
	key, err := writeDetail(dir, detail)
	if err != nil {
		return nil, false, fmt.Errorf("write review: %w", err)
	}
	next.Review = &reviewRecord{Role: r.Role, Light: r.Light, Summary: string(summary), Detail: key,
		Signature: signature, Aspect: float64(frame.Width) / float64(frame.Height)}
	*a = next
	return points, true, nil
}

// 64 位水平亮度差异哈希加九宫格 RGB 均差，两个条件同时满足才作为可比较候选。
func sceneDistance(a, b *reviewRecord) int {
	if math.Abs(a.Aspect/b.Aspect-1) > .08 {
		return -1
	}
	x, y := a.Signature, b.Signature
	n := bits.OnesCount64(binary.BigEndian.Uint64(x) ^ binary.BigEndian.Uint64(y))
	if n > 13 {
		return -1
	}
	diff := 0
	for i := 8; i < len(x); i++ {
		d := int(x[i]) - int(y[i])
		diff += max(d, -d)
	}
	if diff > 27*27 {
		return -1
	}
	return n*54 + diff
}

// 只与最近的组首张比较，限制时间跨度，避免相似度传递把移动过程连成一组。
func groupScenes(rows map[string]*asset) map[string]string {
	var frames []*asset
	for _, a := range rows {
		if a.Stamp > 0 && a.Review != nil && len(a.Review.Signature) == 35 {
			frames = append(frames, a)
		}
	}
	sort.Slice(frames, func(i, j int) bool {
		if frames[i].Stamp != frames[j].Stamp {
			return frames[i].Stamp > frames[j].Stamp
		}
		return frames[i].ID < frames[j].ID
	})
	groups := make(map[string]string)
	var anchors []*asset
	for _, a := range frames {
		var best *asset
		score := math.MaxInt
		for i := len(anchors) - 1; i >= 0; i-- {
			b := anchors[i]
			if b.Stamp-a.Stamp > 90 {
				anchors = anchors[i+1:]
				break
			}
			if d := sceneDistance(a.Review, b.Review); d >= 0 && d < score {
				best = b
				score = d
			}
		}
		if best == nil {
			anchors = append(anchors, a)
			if len(anchors) > 32 {
				anchors = anchors[1:]
			}
			continue
		}
		if groups[best.ID] == "" {
			groups[best.ID] = fmt.Sprintf("%012d-%s", best.Stamp, digest(best.ID)[:20])
		}
		groups[a.ID] = groups[best.ID]
	}
	return groups
}

// 首次上线只等待一个检查点。后续循环沿用 NAS 或辅助机原有的批次上限。
func reviewBatchLimit(rows map[string]*asset, limit int) int {
	for _, a := range rows {
		if a.Review != nil {
			return limit
		}
	}
	return min(limit, 350)
}
