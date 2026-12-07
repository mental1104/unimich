package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// personThumbnailName 只允许原人物 UUID JPEG，不允许资产派生图 thumbnail.webp 等其他文件名。
var personThumbnailName = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.jpeg$`)

// RemovePersonThumbnail 在 ctx 下仅删除 ownerID/groupID 版本已登记的人物 JPEG；迁组可能保留旧组文件名。
// root 防止符号链接逃逸；任意原片、其他 owner 的图及目录均不得通过此入口删除。
func (s *MediaFiles) RemovePersonThumbnail(ctx context.Context, ownerID, groupID, path string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if path == "" {
		return nil
	}
	absolute := path
	if !filepath.IsAbs(absolute) {
		absolute = filepath.Join("/usr/src/app", absolute)
	}
	relative, e := filepath.Rel(s.location, absolute)
	// reassignCluster 只改人物组 ID，不改已登记的派生图路径；不能再要求文件名等于新 groupID。
	if e != nil || groupID == "" || !strings.HasPrefix(relative, filepath.Join("thumbs", ownerID)+string(filepath.Separator)) || !personThumbnailName.MatchString(filepath.Base(relative)) {
		return errors.New("person thumbnail path outside owned derivatives")
	}
	e = s.root.Remove(relative)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}
