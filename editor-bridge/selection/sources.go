package selection

import (
	"context"
	"encoding/json"
	"errors"
	"io"
)

// 只展示当前账号仍有权读取的来源。关联来自上传时的选片清单，不推断实际剪辑轨道。
func (s Client) Sources(ctx context.Context, id string) (Results, error) {
	var out Results
	if !uuid.MatchString(id) {
		return out, errors.New("invalid asset id")
	}
	body, err := s.request(ctx, "GET", "assets/"+id+"/metadata/unimich.editor", nil)
	if err != nil {
		return out, err
	}
	var metadata struct {
		Value struct{ SelectionAssetIDs []string }
	}
	err = json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&metadata)
	body.Close()
	ids := metadata.Value.SelectionAssetIDs
	if err != nil || len(ids) == 0 || len(ids) > 500 {
		return out, errors.New("invalid sources")
	}
	seen := map[string]bool{}
	for _, source := range ids {
		if !uuid.MatchString(source) || seen[source] || source == id {
			continue
		}
		seen[source] = true
		body, err = s.request(ctx, "GET", "assets/"+source, nil)
		if err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			continue
		}
		var item Item
		err = json.NewDecoder(io.LimitReader(body, 16<<20)).Decode(&item)
		body.Close()
		if err == nil && item.ID == source && valid(source, item.OriginalFileName) {
			item.Supported = (item.Type == "IMAGE" && photo.MatchString(item.OriginalFileName)) || (item.Type == "VIDEO" && video.MatchString(item.OriginalFileName))
			out.Items = append(out.Items, item)
		}
	}
	return out, nil
}
