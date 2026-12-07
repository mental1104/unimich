package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// uploadBackup 在调用方已持有原851锁期间提交actor的input到target；成功/重复均不保留普通暂存文件。
// 原片、旁车发布和建档失败在释放锁前撤销本次资源，不覆盖历史路径或原有数据库记录。
func (s *Media) uploadBackup(ctx context.Context, actor domain.Actor, input domain.MediaCreate, target domain.BackupUploadTarget) (result domain.MediaResult, err error) {
	duplicate, err := s.Duplicate(ctx, actor, input.File.Hash)
	if err != nil {
		return result, err
	}
	if duplicate != nil {
		return *duplicate, nil
	}
	if input.MotionID != nil {
		if err = s.beforeUploadMotion(ctx, actor, *input.MotionID); err != nil {
			return result, err
		}
	}
	publication, err := s.files.PublishBackup(ctx, target, input, func(checksum []byte) (bool, error) {
		return s.store.BackupPathReserved(ctx, actor.User.ID, target.LibraryID, checksum)
	})
	var id string
	defer func() {
		if err == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var rowErr error
		if id != "" {
			rowErr = s.store.RemoveFailedBackupUpload(cleanup, actor.User.ID, id)
		}
		fileErr := s.files.UndoBackupPublication(cleanup, publication)
		if rowErr != nil || fileErr != nil {
			err = errors.Join(err, rowErr, fileErr)
		}
	}()
	if err != nil {
		return result, err
	}
	input.File.Path = publication.OriginalPath
	input.LibraryID = &target.LibraryID
	if input.Sidecar != nil {
		sidecar := *input.Sidecar
		sidecar.Path = *publication.SidecarPath
		input.Sidecar = &sidecar
	}
	id, err = s.store.CreateMedia(ctx, actor.User.ID, input)
	if err != nil {
		return result, err
	}
	capture, err := s.files.CaptureBackupUpload(ctx, target, id, input)
	if err != nil {
		return result, err
	}
	if err = s.store.CaptureBackupUpload(ctx, actor.User.ID, id, input, capture); err != nil {
		return result, err
	}
	if _, err = s.jobs.ExtractMetadata(ctx, id, input.File.Type); err != nil {
		return result, err
	}
	if err = s.workflows.Trigger(ctx, actor.User.ID, id, "AssetCreate"); err != nil {
		return result, err
	}
	return domain.MediaResult{ID: id, Status: "created"}, nil
}
