package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"path/filepath"
	"strings"
)

// OriginalRevision 只返回工作台已有权限范围内的内容版本；未启用内容存储时禁止原片替换。
func (c *PhotoEditCommitter) OriginalRevision(ctx context.Context, actor domain.Actor, id string) (int64, string, error) {
	if _, err := c.service.source(ctx, actor, id); err != nil {
		return 0, "", err
	}
	store, ok := c.store.(ports.PhotoEditOriginalStore)
	if !ok || c.media.content == nil {
		return 0, "", fault(domain.Unavailable, "Original replacement unavailable")
	}
	n, version, _, err := store.PhotoEditOriginalRevision(ctx, actor.User.ID, id, "00000000-0000-0000-0000-000000000000")
	return n, version, err
}

// ReplaceOriginal 为本人明确选择的手工版本切换同一资产的内容引用；不覆盖共享文件，不改变原叠放入口。
// 首次旧资产先保存可恢复原片，后续失败保留原版；ctx 取消不伪造提交，operation持久去重允许重试。
func (c *PhotoEditCommitter) ReplaceOriginal(ctx context.Context, actor domain.Actor, assetID, id, operation, sourceVersion string, expected int64) (domain.PhotoEditVersion, error) {
	source, err := c.service.source(ctx, actor, assetID)
	if err != nil {
		return domain.PhotoEditVersion{}, err
	}
	row, err := c.service.version(ctx, actor, assetID, id)
	if err != nil {
		return row, err
	}
	if expected < 0 || row.Kind != "upload" || source.LivePhotoVideoID != nil || source.Offline {
		return row, fault(domain.Invalid, "A current owned still photo and uploaded edit are required")
	}
	if err = c.update.requireMutable(ctx, actor, []string{assetID}); err != nil {
		return row, err
	}
	store, ok := c.store.(ports.PhotoEditOriginalStore)
	if !ok || c.media.content == nil {
		return row, fault(domain.Unavailable, "Original replacement unavailable")
	}
	operation = photoOriginalOperationID(assetID, id, operation)
	revision, actualSourceVersion, applied, err := store.PhotoEditOriginalRevision(ctx, actor.User.ID, assetID, operation)
	if err != nil {
		return row, err
	}
	if !applied {
		if revision != expected || (revision == 0 && sourceVersion != actualSourceVersion) {
			return row, fault(domain.Conflict, "Original content revision changed")
		}
		stage := func(name string, stream interface{ Read([]byte) (int, error) }) (domain.StagedMedia, error) {
			return c.media.files.Stage(ctx, actor.User.ID, name, filepath.Ext(name), "IMAGE", stream)
		}
		if revision == 0 {
			download, cause := c.service.read.File(ctx, actor, assetID, "original", false)
			if cause != nil {
				return row, cause
			}
			original, cause := stage(source.OriginalName, download.Stream)
			_ = download.Stream.Close()
			if cause != nil {
				return row, cause
			}
			defer c.media.Discard(original)
			binding, release, cause := c.media.content.Prepare(ctx, original)
			if cause != nil {
				return row, cause
			}
			if binding == nil {
				_ = release()
				return row, fault(domain.Unavailable, "Photo content storage is disabled")
			}
			cause = store.PreservePhotoEditOriginal(ctx, source, *binding, actualSourceVersion)
			cause = errors.Join(cause, release())
			if cause != nil {
				return row, cause
			}
		}
		stream, _, cause := c.service.files.File(ctx, row.OwnerID, row.ID, "image."+row.Extension)
		if cause != nil {
			return row, cause
		}
		filename := strings.TrimSuffix(row.Filename, filepath.Ext(row.Filename)) + "." + row.Extension
		file, cause := stage(filename, stream)
		_ = stream.Close()
		if cause != nil {
			return row, cause
		}
		defer c.media.Discard(file)
		binding, release, cause := c.media.content.Prepare(ctx, file)
		if cause != nil {
			return row, cause
		}
		defer release()
		if binding == nil {
			return row, fault(domain.Unavailable, "Photo content storage is disabled")
		}
		if cause = store.ReplacePhotoEditOriginal(ctx, source, operation, revision, *binding, filename, file.Path, actualSourceVersion); cause != nil {
			return row, cause
		}
	}
	// 即使首次提交后队列/响应失败，重试也只重交元数据任务，不追加版本或重复扣配额。
	if err = c.tasks.QueueAssetTasks(ctx, []string{assetID}, "metadata-extraction", true); err != nil {
		return row, err
	}
	if _, err = c.media.jobs.ExtractMetadata(ctx, assetID, "IMAGE"); err != nil {
		return row, err
	}
	return row, nil
}

// photoOriginalOperationID 把幂等身份绑定至完整资源路径，不能把另一工作台版本的回执当成本次成功。
func photoOriginalOperationID(asset, version, request string) string {
	sum := sha256.Sum256([]byte("fork-photo-original-v1\x00" + asset + "\x00" + version + "\x00" + request))
	sum[6] = (sum[6] & 15) | 128
	sum[8] = (sum[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}
