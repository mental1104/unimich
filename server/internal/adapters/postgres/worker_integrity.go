package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerIntegrityReports 在ctx下流式读取原类型报告，无额外排序；checksum=true按原path左连资产而非assetId。
func (s *IdentityStore) WorkerIntegrityReports(ctx context.Context, kind string, checksum bool) iter.Seq2[ports.WorkerIntegrityItem, error] {
	return func(yield func(ports.WorkerIntegrityItem, error) bool) {
		query := `SELECT r.id,r.path,NULL::text AS checksum FROM integrity_report r WHERE r.type=$1`
		if checksum {
			query = `SELECT r.id,r.path,encode(a.checksum,'hex') AS checksum FROM integrity_report r LEFT JOIN asset a ON a."originalPath"=r.path WHERE r.type=$1`
		}
		rows, err := s.pool.Query(ctx, query, kind)
		if err != nil {
			yield(ports.WorkerIntegrityItem{}, workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var item ports.WorkerIntegrityItem
			var id string
			if err = rows.Scan(&id, &item.Path, &item.Checksum); err != nil {
				yield(item, workerStoreFailure(err))
				return
			}
			item.ReportID = &id
			if !yield(item, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield(ports.WorkerIntegrityItem{}, workerStoreFailure(err))
		}
	}
}

// WorkerIntegrityMissingPaths 在ctx下保留原未删原片UNION ALL全部派生行，再按引用而非path关联旧缺失报告。
// 同一路径的不同引用可生成多行，不能DISTINCT或仅按path查报告。
func (s *IdentityStore) WorkerIntegrityMissingPaths(ctx context.Context) iter.Seq2[ports.WorkerIntegrityItem, error] {
	return func(yield func(ports.WorkerIntegrityItem, error) bool) {
		rows, err := s.pool.Query(ctx, `SELECT p.path,p."assetId",p."fileAssetId",r.id FROM (SELECT "originalPath" AS path,id AS "assetId",NULL::uuid AS "fileAssetId" FROM asset WHERE "deletedAt" IS NULL UNION ALL SELECT path,NULL::uuid AS "assetId",id AS "fileAssetId" FROM asset_file)p LEFT JOIN integrity_report r ON r.type='missing_file' AND(r."assetId"=p."assetId" OR r."fileAssetId"=p."fileAssetId")`)
		if err != nil {
			yield(ports.WorkerIntegrityItem{}, workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var item ports.WorkerIntegrityItem
			if err = rows.Scan(&item.Path, &item.AssetID, &item.FileAssetID, &item.ReportID); err != nil {
				yield(item, workerStoreFailure(err))
				return
			}
			if !yield(item, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield(ports.WorkerIntegrityItem{}, workerStoreFailure(err))
		}
	}
}

// WorkerIntegrityChecksumAssets 在ctx下按原createdAt升序扫描内部未删资产；marker包含式>=，无额外id排序或checksumAlgorithm过滤。
func (s *IdentityStore) WorkerIntegrityChecksumAssets(ctx context.Context, marker *time.Time) iter.Seq2[ports.WorkerIntegrityChecksumAsset, error] {
	return func(yield func(ports.WorkerIntegrityChecksumAsset, error) bool) {
		query := `SELECT a."originalPath",a.checksum,a."createdAt",a.id,r.id FROM asset a LEFT JOIN integrity_report r ON r."assetId"=a.id AND r.type='checksum_mismatch' WHERE a."deletedAt" IS NULL AND a."isExternal"=false`
		args := []any{}
		if marker != nil {
			query += ` AND a."createdAt">=$1`
			args = append(args, *marker)
		}
		query += ` ORDER BY a."createdAt" ASC`
		rows, err := s.pool.Query(ctx, query, args...)
		if err != nil {
			yield(ports.WorkerIntegrityChecksumAsset{}, workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var item ports.WorkerIntegrityChecksumAsset
			if err = rows.Scan(&item.Path, &item.Checksum, &item.CreatedAt, &item.AssetID, &item.ReportID); err != nil {
				yield(item, workerStoreFailure(err))
				return
			}
			if !yield(item, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield(ports.WorkerIntegrityChecksumAsset{}, workerStoreFailure(err))
		}
	}
}

// WorkerIntegrityDeleteCandidates 在ctx下按原property分组报告；filterSet区分缺失与显式null，双引用不跨组去重。
func (s *IdentityStore) WorkerIntegrityDeleteCandidates(ctx context.Context, property string, kind *string, filterSet bool) iter.Seq2[ports.WorkerIntegrityItem, error] {
	return func(yield func(ports.WorkerIntegrityItem, error) bool) {
		query := `SELECT id,path,"assetId","fileAssetId" FROM integrity_report WHERE `
		switch property {
		case "assetId":
			query += `"assetId" IS NOT NULL`
		case "fileAssetId":
			query += `"fileAssetId" IS NOT NULL`
		case "":
			query += `"assetId" IS NULL AND "fileAssetId" IS NULL`
		default:
			yield(ports.WorkerIntegrityItem{}, errors.New("invalid integrity report property"))
			return
		}
		args := []any{}
		if filterSet {
			query += ` AND type=$1`
			args = append(args, kind)
		}
		rows, err := s.pool.Query(ctx, query, args...)
		if err != nil {
			yield(ports.WorkerIntegrityItem{}, workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var item ports.WorkerIntegrityItem
			if err = rows.Scan(&item.ID, &item.Path, &item.AssetID, &item.FileAssetID); err != nil {
				yield(item, workerStoreFailure(err))
				return
			}
			if !yield(item, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield(ports.WorkerIntegrityItem{}, workerStoreFailure(err))
		}
	}
}

// WorkerIntegrityAssetPaths 在ctx下查原片或encoded_video任一命中行，两种路径都进入原tracked集合，不过滤软删除。
func (s *IdentityStore) WorkerIntegrityAssetPaths(ctx context.Context, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, s.workerIntegrityEmptyPaths(ctx, "asset")
	}
	rows, err := s.queries.WorkerIntegrityAssetPaths(ctx, paths)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	result := make([]string, 0, len(rows)*2)
	for _, row := range rows {
		result = append(result, row.OriginalPath)
		if row.EncodedVideoPath != nil {
			result = append(result, *row.EncodedVideoPath)
		}
	}
	return result, nil
}

// WorkerIntegrityFilePaths 在ctx下返回原全部编辑/未编辑派生文件路径，无额外类型限制。
func (s *IdentityStore) WorkerIntegrityFilePaths(ctx context.Context, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, s.workerIntegrityEmptyPaths(ctx, "asset_file")
	}
	rows, err := s.queries.WorkerIntegrityFilePaths(ctx, paths)
	return rows, workerStoreFailure(err)
}

// WorkerIntegrityPersonPaths 在ctx下保留隐藏/共享人物版本的缩略图引用，不按当前用户收窄。
func (s *IdentityStore) WorkerIntegrityPersonPaths(ctx context.Context, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, s.workerIntegrityEmptyPaths(ctx, "person")
	}
	rows, err := s.queries.WorkerIntegrityPersonPaths(ctx, paths)
	return rows, workerStoreFailure(err)
}

// workerIntegrityEmptyPaths 在ctx下执行原Kysely空IN表达式；不能把原42601失败借ANY空数组静默改为成功。
// table只接受本适配器固定枚举，不拼接用户值，真实PG错误保留源message。
func (s *IdentityStore) workerIntegrityEmptyPaths(ctx context.Context, table string) error {
	query := `SELECT "originalPath" FROM asset WHERE "originalPath" IN ()`
	if table == "asset_file" {
		query = `SELECT path FROM asset_file WHERE path IN ()`
	}
	if table == "person" {
		query = `SELECT "thumbnailPath" FROM person WHERE "thumbnailPath" IN ()`
	}
	_, err := s.pool.Exec(ctx, query)
	return workerStoreFailure(err)
}

// WorkerIntegrityTrackedPaths 在ctx下通过原UNION重查原片/派生/人物路径，删除文件前必须执行，不能只信旧报告。
func (s *IdentityStore) WorkerIntegrityTrackedPaths(ctx context.Context, paths []string) ([]string, error) {
	rows, err := s.queries.WorkerIntegrityTrackedPaths(ctx, paths)
	return rows, workerStoreFailure(err)
}

// CreateWorkerIntegrityReports 在ctx下单次批量upsertitems，空输入无SQL；冲突只替换两个引用。
func (s *IdentityStore) CreateWorkerIntegrityReports(ctx context.Context, items []ports.WorkerIntegrityReportWrite) error {
	if len(items) == 0 {
		return nil
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.CreateWorkerIntegrityReports(ctx, raw))
}

// DeleteWorkerIntegrityReports 在ctx下单次删除ids，空输入无SQL，不扩大到同路径的其他类型报告。
func (s *IdentityStore) DeleteWorkerIntegrityReports(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return workerStoreFailure(s.queries.DeleteWorkerIntegrityReports(ctx, ids))
}

// WorkerIntegrityAssetCount 在ctx下读取包括外部和软删除的原全量分母，错误不伪装为零。
func (s *IdentityStore) WorkerIntegrityAssetCount(ctx context.Context) (int64, error) {
	n, err := s.queries.WorkerIntegrityAssetCount(ctx)
	return n, workerStoreFailure(err)
}

// WorkerIntegrityCheckpoint 在ctx下读取原持久checkpoint，缺失返回nil而不是新建或清空。
func (s *IdentityStore) WorkerIntegrityCheckpoint(ctx context.Context) (json.RawMessage, error) {
	raw, err := s.queries.WorkerIntegrityCheckpoint(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return raw, workerStoreFailure(err)
}

// SaveWorkerIntegrityCheckpoint 在ctx下覆盖原键；nil写{}，日期按原JS Date毫秒UTC，不保留PG微秒。
func (s *IdentityStore) SaveWorkerIntegrityCheckpoint(ctx context.Context, date *time.Time) error {
	value := map[string]string{}
	if date != nil {
		value["date"] = date.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.SaveWorkerIntegrityCheckpoint(ctx, raw))
}

// TrashWorkerIntegrityAssets 在ctx下将ids标回收站，now是原作业执行时刻；不删除原片或其派生内容。
func (s *IdentityStore) TrashWorkerIntegrityAssets(ctx context.Context, ids []string, now time.Time) error {
	return workerStoreFailure(s.queries.TrashWorkerIntegrityAssets(ctx, sqlcgen.TrashWorkerIntegrityAssetsParams{Ids: ids, Now: now}))
}

// DeleteWorkerIntegrityAssetFiles 在ctx下删除指定派生行，完整schema FK沿原级联报告；不unlink文件。
func (s *IdentityStore) DeleteWorkerIntegrityAssetFiles(ctx context.Context, ids []string) error {
	return workerStoreFailure(s.queries.DeleteWorkerIntegrityAssetFiles(ctx, ids))
}

var _ ports.WorkerIntegrityStore = (*IdentityStore)(nil)
