package selection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"time"
)

type StackInfo struct {
	ID, PrimaryAssetID string
}

func rawFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".nef", ".arw", ".cr2", ".cr3", ".dng", ".raf", ".rw2":
		return true
	}
	return false
}

// 同一张相机照片的 JPEG 与 RAW 可能按不同时区命名。只用已有权限可见的同组、同一拍摄时刻的唯一 RAW。
// 不以文件名猜测，也不把明确选中的非主版本换成原片。
func (s Client) pairedRAW(ctx context.Context, a Item) (Item, error) {
	ext := strings.ToLower(filepath.Ext(a.OriginalFileName))
	if a.Type != "IMAGE" || (ext != ".jpg" && ext != ".jpeg") || a.Stack == nil || !uuid.MatchString(a.Stack.ID) || a.Stack.PrimaryAssetID != a.ID {
		return a, nil
	}
	at, err := time.Parse(time.RFC3339Nano, a.FileCreatedAt)
	if err != nil {
		return a, nil
	}
	// API 输出以毫秒为单位。查询前后各一毫秒，结果仍严格核对时间，避免数据库精度截断。
	data, err := json.Marshal(map[string]any{"type": "IMAGE", "takenAfter": at.Add(-time.Millisecond), "takenBefore": at.Add(time.Millisecond), "size": 100, "page": 1})
	if err != nil {
		return a, err
	}
	body, err := s.request(ctx, "POST", "search/metadata", bytes.NewReader(data))
	if err != nil {
		return a, err
	}
	defer body.Close()
	var page struct{ Assets Results }
	if err = json.NewDecoder(io.LimitReader(body, 8<<20)).Decode(&page); err != nil {
		return a, err
	}
	if page.Assets.NextPage != "" {
		return a, nil
	}
	var match Item
	for _, b := range page.Assets.Items {
		if b.Stack == nil || *b.Stack != *a.Stack || b.Type != "IMAGE" || b.ID == a.ID || !rawFile(b.OriginalFileName) || !valid(b.ID, b.OriginalFileName) {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, b.FileCreatedAt)
		if err != nil || !t.Equal(at) {
			continue
		}
		if match.ID != "" && match.ID != b.ID {
			return a, nil
		}
		match = b
	}
	if match.ID == "" || match.IsOffline {
		return a, nil
	}
	return match, nil
}

// 保留首次出现的位置，相簿本身同时包含两个格式时只交接一次。
func (s Client) DeliveryIDs(ctx context.Context, items []Item, preferRAW bool) ([]string, int, error) {
	ids := make([]string, 0, len(items))
	seen := map[string]bool{}
	count := 0
	for _, a := range items {
		if preferRAW {
			var err error
			a, err = s.pairedRAW(ctx, a)
			if err != nil {
				return nil, 0, errors.New("无法核对 RAW 配对，请检查连接后重试或关闭优先 RAW")
			}
			if seen[a.ID] {
				continue
			}
			seen[a.ID] = true
		}
		if rawFile(a.OriginalFileName) {
			count++
		}
		ids = append(ids, a.ID)
	}
	return ids, count, nil
}
