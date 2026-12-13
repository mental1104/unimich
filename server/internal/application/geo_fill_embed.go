package application

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// 每次操作需要同时验证两份完整的图像，限制并发，避免批量点击让大量暂存件和 ExifTool 同时驻留。
var geoFillWriters = make(chan struct{}, 2)

// EmbedGeoFill 将已确认的坐标写入本人的独立文件版本。仅切换逻辑原片，保留旧版本、拍摄时间与编辑记录。
// 位置信息已经过确认并落库，不主动重提取日期，避免无时区照片因新增 GPS 而重新推算拍摄时刻。
func (c *PhotoEditCommitter) EmbedGeoFill(ctx context.Context, actor domain.Actor, id, batch string) error {
	if actor.SharedLink != nil || !domain.ValidSceneUUID(id) || !domain.ValidSceneUUID(batch) {
		return fault(domain.Invalid, "An owned photo and confirmation batch are required")
	}
	store, ok := c.store.(ports.GeoFillOriginalStore)
	files, canWrite := c.media.files.(ports.GeoFillFiles)
	if !ok || !canWrite || c.media.content == nil {
		return fault(domain.Unavailable, "Photo version storage unavailable")
	}
	select {
	case geoFillWriters <- struct{}{}:
		defer func() { <-geoFillWriters }()
	case <-ctx.Done():
		return ctx.Err()
	}
	source, err := c.service.ownedPhoto(ctx, actor, id)
	if err != nil {
		return err
	}
	if err = c.update.requireMutable(ctx, actor, []string{id}); err != nil {
		return err
	}
	extension := filepath.Ext(source.OriginalName)
	switch strings.ToLower(extension) {
	case ".jpg", ".jpeg", ".png", ".heic", ".heif":
	default:
		return fault(domain.Invalid, "GPS embedding supports JPEG, PNG and HEIC still photos")
	}
	if source.LivePhotoVideoID != nil || source.Offline {
		return fault(domain.Invalid, "Live and offline photos cannot be embedded")
	}
	state, err := store.ReadGeoFillOriginal(ctx, actor.User.ID, id, batch, photoOriginalOperationID(id, "geo-fill", batch))
	if err != nil || state.Embedded {
		return err
	}
	download, err := c.service.read.File(ctx, actor, id, "original", false)
	if err != nil {
		return err
	}
	const limit = 64 << 20
	if download.Stat.Size <= 0 || download.Stat.Size > limit {
		_ = download.Stream.Close()
		return fault(domain.Invalid, "Image is outside the verifiable size range")
	}
	original, err := c.media.files.Stage(ctx, actor.User.ID, source.OriginalName, extension, "IMAGE", io.LimitReader(download.Stream, limit+1))
	_ = download.Stream.Close()
	if err != nil {
		return err
	}
	defer c.media.Discard(original)
	if original.Evidence == nil || original.Size != download.Stat.Size || !bytes.Equal(state.SHA1, original.Hash) ||
		(len(state.SHA256) > 0 && !bytes.Equal(state.SHA256, original.Evidence.FileSHA256)) {
		return fault(domain.Conflict, "Original file changed before GPS write")
	}
	state.SHA256 = original.Evidence.FileSHA256
	next, err := files.StageGeoFill(ctx, actor.User.ID, original, state.Latitude, state.Longitude)
	if err != nil {
		return err
	}
	defer c.media.Discard(next)
	// 旧图库先保留可恢复版本并释放指纹锁；图像主体相同，不能同时持有两把同指纹锁。
	if state.Revision == 0 {
		binding, release, cause := c.media.content.Prepare(ctx, original)
		if cause != nil {
			return cause
		}
		if binding == nil {
			_ = release()
			return fault(domain.Unavailable, "Photo content storage is disabled")
		}
		cause = store.PreservePhotoEditOriginal(ctx, source, *binding, state.SourceVersion)
		if cause = errors.Join(cause, release()); cause != nil {
			return cause
		}
	}
	binding, release, err := c.media.content.Prepare(ctx, next)
	if err != nil {
		return err
	}
	defer release()
	if binding == nil {
		return fault(domain.Unavailable, "Photo content storage is disabled")
	}
	if next.Evidence == nil || !binding.Evidence.MatchesFile(*next.Evidence) {
		return fault(domain.Conflict, "Embedded file changed before publication")
	}
	return store.CommitGeoFillOriginal(ctx, source, state, *binding, next.Path)
}
