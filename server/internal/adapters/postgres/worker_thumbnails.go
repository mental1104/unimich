package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
	"time"
)

// workerThumbnailUnsupportedPatterns 冻结原mimeTypes.webUnsupportedImage键，SQL仍沿f_unaccent/LIKE的大小写和后缀语义。
var workerThumbnailUnsupportedPatterns = []string{"%.3fr", "%.ari", "%.arw", "%.cap", "%.cin", "%.cr2", "%.cr3", "%.crw", "%.dcr", "%.dng", "%.erf", "%.fff", "%.iiq", "%.k25", "%.kdc", "%.mrw", "%.nef", "%.nrw", "%.orf", "%.ori", "%.pef", "%.psd", "%.raf", "%.raw", "%.rw2", "%.rwl", "%.sr2", "%.srf", "%.srw", "%.x3f", "%.heic", "%.heif", "%.hif", "%.insp", "%.jp2", "%.jpe", "%.jxl", "%.mpo", "%.svg", "%.tif", "%.tiff"}

// WorkerThumbnailAssets 在ctx下保留原缺文件/编辑fullsize/thumbhash/可选不支持格式条件，不改变JOIN和case敏感性。
func (s *IdentityStore) WorkerThumbnailAssets(ctx context.Context, force, fullsize bool) iter.Seq2[ports.WorkerThumbnailCandidate, error] {
	return func(yield func(ports.WorkerThumbnailCandidate, error) bool) {
		query := `SELECT a.id,a."isEdited" FROM asset a`
		args := []any{}
		if !force {
			query += ` JOIN asset_job_status js ON js."assetId"=a.id`
		}
		query += ` WHERE a."deletedAt" IS NULL AND a.visibility<>'hidden'`
		if !force {
			query += ` AND NOT EXISTS(SELECT 1 FROM fork_asset_task_status s WHERE s."assetId"=a.id AND s."taskName"='thumbnail-generation' AND s.status='skipped' AND s."errorMessage"='no-media-streams' AND s."completedAt">=a."updatedAt") AND(NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='thumbnail') OR NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview') OR(a."isEdited" IS TRUE AND NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='fullsize' AND f."isEdited" IS TRUE))OR a.thumbhash IS NULL`
			if fullsize {
				query += ` OR(NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='fullsize') AND f_unaccent(a."originalFileName")LIKE ANY($1::text[]))`
				args = append(args, workerThumbnailUnsupportedPatterns)
			}
			query += `)`
		}
		rows, err := s.pool.Query(ctx, query, args...)
		if err != nil {
			yield(ports.WorkerThumbnailCandidate{}, workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var asset ports.WorkerThumbnailCandidate
			if err = rows.Scan(&asset.ID, &asset.IsEdited); err != nil {
				yield(ports.WorkerThumbnailCandidate{}, workerStoreFailure(err))
				return
			}
			if !yield(asset, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield(ports.WorkerThumbnailCandidate{}, workerStoreFailure(err))
		}
	}
}

// WorkerThumbnailPeople 在ctx下保留原全局人物流，force=false只选thumbnailPath为空串，隐藏人物仍可选。
func (s *IdentityStore) WorkerThumbnailPeople(ctx context.Context, force bool) iter.Seq2[ports.WorkerThumbnailPerson, error] {
	return func(yield func(ports.WorkerThumbnailPerson, error) bool) {
		query := `SELECT "ownerId","personGroupId","faceAssetId" FROM person`
		if !force {
			query += ` WHERE "thumbnailPath"=''`
		}
		rows, err := s.pool.Query(ctx, query)
		if err != nil {
			yield(ports.WorkerThumbnailPerson{}, workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var person ports.WorkerThumbnailPerson
			if err = rows.Scan(&person.OwnerID, &person.PersonGroupID, &person.FaceAssetID); err != nil {
				yield(ports.WorkerThumbnailPerson{}, workerStoreFailure(err))
				return
			}
			if !yield(person, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield(ports.WorkerThumbnailPerson{}, workerStoreFailure(err))
		}
	}
}

// WorkerThumbnailRandomFace 返回原第一张有效脸，缺失为nil，不额外读取原片或人物归属。
func (s *IdentityStore) WorkerThumbnailRandomFace(ctx context.Context, group string) (*string, error) {
	id, err := s.queries.WorkerThumbnailRandomFace(ctx, &group)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	return &id, nil
}

// SetWorkerThumbnailPersonFace 独立提交owner/group的有效脸引用，失败保留此前人物修改和已排队资产。
func (s *IdentityStore) SetWorkerThumbnailPersonFace(ctx context.Context, owner, group, face string) error {
	return workerStoreFailure(s.queries.SetWorkerThumbnailPersonFace(ctx, sqlcgen.SetWorkerThumbnailPersonFaceParams{OwnerID: owner, PersonGroupID: group, FaceID: face}))
}

// QueueWorkerThumbnailTasks 提交原普通缩略图阶段账本，保留attempts、递增旧generation。
func (s *IdentityStore) QueueWorkerThumbnailTasks(ctx context.Context, ids []string, now time.Time) error {
	return workerStoreFailure(s.queries.QueueWorkerThumbnailTasks(ctx, sqlcgen.QueueWorkerThumbnailTasksParams{Ids: ids, Now: now}))
}

// FailWorkerThumbnailTask 对原生产失败尽力标记当前普通资产任务，不污染编辑或人物阶段。
func (s *IdentityStore) FailWorkerThumbnailTask(ctx context.Context, id string, cause error) error {
	return s.FailWorkerTask(ctx, domain.WorkerTaskRef{AssetID: id, Stage: "thumbnail-generation"}, cause, false)
}

// WorkerPersonThumbnailData 在ctx下按owner/group读取原快照；缺人物/脸/资产或脸已删除返回nil。
func (s *IdentityStore) WorkerPersonThumbnailData(ctx context.Context, owner, group string) (*ports.WorkerPersonThumbnailData, error) {
	raw, err := s.queries.WorkerPersonThumbnailData(ctx, sqlcgen.WorkerPersonThumbnailDataParams{OwnerID: owner, PersonGroupID: group})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var data ports.WorkerPersonThumbnailData
	if err = json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

// SaveWorkerPersonThumbnail 独立提交原人物路径，同值身份字段保留原更新语义，不回写脸坐标或原片。
func (s *IdentityStore) SaveWorkerPersonThumbnail(ctx context.Context, owner, group, path string) error {
	return workerStoreFailure(s.queries.SaveWorkerPersonThumbnail(ctx, sqlcgen.SaveWorkerPersonThumbnailParams{OwnerID: owner, PersonGroupID: group, Path: path}))
}
