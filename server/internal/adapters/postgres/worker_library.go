package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
	"strings"
	"sync"
	"time"
)

// workerLibraryRows 将原JSON行解为独立类型切片；raw只读，任何不符合真实快照的值直接报错。
func workerLibraryRows[T any](raw [][]byte) ([]T, error) {
	result := make([]T, 0, len(raw))
	for _, row := range raw {
		var value T
		if err := json.Unmarshal(row, &value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}

// WorkerLibrary 在ctx下读取原未删除库；缺库返回nil，不能用API的异常映射替换任务skip/failed。
func (s *IdentityStore) WorkerLibrary(ctx context.Context, id string) (*ports.WorkerLibrary, error) {
	raw, err := s.queries.WorkerLibraryByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var library ports.WorkerLibrary
	if err = json.Unmarshal(raw, &library); err != nil {
		return nil, err
	}
	return &library, nil
}

// WorkerLibraries 保留原createdAt排序与withDeleted开关，不额外按owner过滤全局维护任务。
func (s *IdentityStore) WorkerLibraries(ctx context.Context, withDeleted bool) ([]ports.WorkerLibrary, error) {
	raw, err := s.queries.WorkerLibraries(ctx, withDeleted)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	return workerLibraryRows[ports.WorkerLibrary](raw)
}

// WorkerDeletedLibraries 读取待删库，不在此改变资产状态或尝试删除原片。
func (s *IdentityStore) WorkerDeletedLibraries(ctx context.Context) ([]ports.WorkerLibrary, error) {
	raw, err := s.queries.WorkerDeletedLibraries(ctx)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	return workerLibraryRows[ports.WorkerLibrary](raw)
}

// WorkerLibraryAssetIDs 在ctx下流式读取库中全部资产身份；提前停止与错误都会关闭rows。
func (s *IdentityStore) WorkerLibraryAssetIDs(ctx context.Context, library string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		rows, err := s.pool.Query(ctx, `SELECT id FROM asset WHERE "libraryId"=$1`, library)
		if err != nil {
			yield("", workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				yield("", workerStoreFailure(err))
				return
			}
			if !yield(id, nil) {
				return
			}
		}
		if err = rows.Err(); err != nil {
			yield("", workerStoreFailure(err))
		}
	}
}

// WorkerLibraryAssetCount 包含离线、已删和版本记录，与原getLibraryAssetCount一致。
func (s *IdentityStore) WorkerLibraryAssetCount(ctx context.Context, library string) (int64, error) {
	count, err := s.queries.WorkerLibraryAssetCount(ctx, &library)
	return count, workerStoreFailure(err)
}

// WorkerLibrarySyncAssets 不按job.libraryId再过滤，只排除原backup版本，毫秒快照来自同一原查询。
func (s *IdentityStore) WorkerLibrarySyncAssets(ctx context.Context, ids []string) ([]ports.WorkerLibraryAsset, error) {
	raw, err := s.queries.WorkerLibrarySyncAssets(ctx, ids)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	assets, cause := workerLibraryRows[ports.WorkerLibraryAsset](raw)
	if cause != nil {
		return nil, cause
	}
	protected, cause := s.workerLibraryRetainedOriginals(ctx, ids)
	if cause != nil {
		return nil, cause
	}
	out := make([]ports.WorkerLibraryAsset, 0, len(assets))
	for _, asset := range assets {
		if !protected[asset.ID] {
			out = append(out, asset)
		}
	}
	return out, nil
}

// WorkerLibraryPathAsset 按原library/path取第一项，不额外过滤external或backup字段。
func (s *IdentityStore) WorkerLibraryPathAsset(ctx context.Context, library, path string) (*ports.WorkerLibraryAsset, error) {
	raw, err := s.queries.WorkerLibraryPathAsset(ctx, sqlcgen.WorkerLibraryPathAssetParams{LibraryID: library, Path: path})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var asset ports.WorkerLibraryAsset
	if err = json.Unmarshal(raw, &asset); err != nil {
		return nil, err
	}
	protected, cause := s.workerLibraryRetainedOriginals(ctx, []string{asset.ID})
	if cause != nil {
		return nil, cause
	}
	if protected[asset.ID] {
		return nil, nil
	}
	return &asset, nil
}

// WorkerLibraryDirectoryAssets 只选择真实外部源，directory非nil按原分隔符前缀转义LIKE，否则按paths精确集合。
func (s *IdentityStore) WorkerLibraryDirectoryAssets(ctx context.Context, library string, paths []string, directory *string) ([]string, error) {
	var folder *string
	if directory != nil {
		prefix := *directory
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix) + "%"
		folder = &escaped
	}
	ids, err := s.queries.WorkerLibraryDirectoryAssets(ctx, sqlcgen.WorkerLibraryDirectoryAssetsParams{LibraryID: library, Paths: paths, Folder: folder})
	return ids, workerStoreFailure(err)
}

// FilterWorkerLibraryNewPaths 保留输入顺序与重复的新路径；空输入不查库，已有版本原路径也必须被排除。
func (s *IdentityStore) FilterWorkerLibraryNewPaths(ctx context.Context, library string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return []string{}, nil
	}
	existing, err := s.queries.WorkerLibraryExistingPaths(ctx, sqlcgen.WorkerLibraryExistingPathsParams{LibraryID: library, Paths: paths})
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	retained, err := retainedLibraryPaths(ctx, s.pool, library, paths)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(existing))
	for path := range retained {
		known[path] = true
	}
	for _, path := range existing {
		known[path] = true
	}
	fresh := []string{}
	for _, path := range paths {
		if !known[path] {
			fresh = append(fresh, path)
		}
	}
	return fresh, nil
}

// PublishWorkerLibraryAssets 在ctx下按原普通4000并发分块或目标库851短事务发布，失败保留原部分提交边界。
func (s *IdentityStore) PublishWorkerLibraryAssets(ctx context.Context, assets []ports.WorkerLibraryImport, backup bool) (ports.WorkerLibraryPublication, error) {
	result := ports.WorkerLibraryPublication{Created: []string{}, Updated: []string{}, Present: []string{}}
	if len(assets) == 0 {
		return result, nil
	}
	if !backup {
		chunks := (len(assets) + 3999) / 4000
		created := make([][]string, chunks)
		failures := make(chan error, chunks)
		var pending sync.WaitGroup
		for index := 0; index < chunks; index++ {
			pending.Add(1)
			go func() {
				defer pending.Done()
				batch := assets[index*4000 : min((index+1)*4000, len(assets))]
				tx, err := s.pool.Begin(ctx)
				if err == nil {
					defer tx.Rollback(ctx)
					_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(851)`)
					paths := make([]string, len(batch))
					for i, a := range batch {
						paths[i] = a.OriginalPath
					}
					var retained map[string]string
					if err == nil {
						retained, err = retainedLibraryPaths(ctx, tx, batch[0].LibraryID, paths)
					}
					filtered := make([]ports.WorkerLibraryImport, 0, len(batch))
					for _, a := range batch {
						if retained[a.OriginalPath] == "" {
							filtered = append(filtered, a)
						}
					}
					var raw []byte
					if err == nil {
						raw, err = json.Marshal(filtered)
					}
					if err == nil {
						created[index], err = s.queries.WithTx(tx).InsertWorkerLibraryAssets(ctx, raw)
					}
					if err == nil {
						err = tx.Commit(ctx)
					}
				}
				failures <- err
			}()
		}
		pending.Wait()
		close(failures)
		for err := range failures {
			if err != nil {
				return result, workerStoreFailure(err)
			}
		}
		for _, ids := range created {
			result.Created = append(result.Created, ids...)
		}
		return result, nil
	}
	owner, library := assets[0].OwnerID, assets[0].LibraryID
	for _, asset := range assets {
		if library == "" || asset.LibraryID != library || asset.OwnerID != owner {
			return result, errors.New("External asset publication requires one owner and library")
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return result, workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	queries := s.queries.WithTx(tx)
	if err = queries.ConfigureWorkerLibraryPublication(ctx); err != nil {
		return result, workerStoreFailure(err)
	}
	if err = queries.LockWorkerLibraryPublication(ctx); err != nil {
		return result, workerStoreFailure(err)
	}
	if _, err = queries.CheckWorkerLibraryPublication(ctx, sqlcgen.CheckWorkerLibraryPublicationParams{LibraryID: library, OwnerID: owner}); err != nil {
		return result, workerStoreFailure(err)
	}
	paths := make([]string, len(assets))
	for i, a := range assets {
		paths[i] = a.OriginalPath
	}
	retained, err := retainedLibraryPaths(ctx, tx, library, paths)
	if err != nil {
		return result, err
	}
	for _, asset := range assets {
		if id := retained[asset.OriginalPath]; id != "" {
			result.Present = append(result.Present, id)
			continue
		}
		existing, readErr := queries.WorkerLibraryPublishedPath(ctx, sqlcgen.WorkerLibraryPublishedPathParams{LibraryID: library, Path: asset.OriginalPath})
		if readErr == nil {
			result.Present = append(result.Present, existing.ID)
			if asset.ContentChecksum != nil && (existing.ContentChecksum == nil || !bytes.Equal(asset.ContentChecksum, existing.ContentChecksum)) {
				if err = queries.UpdateWorkerLibraryPublishedChecksum(ctx, sqlcgen.UpdateWorkerLibraryPublishedChecksumParams{ID: existing.ID, Checksum: asset.ContentChecksum}); err != nil {
					return result, workerStoreFailure(err)
				}
				result.Updated = append(result.Updated, existing.ID)
			}
			continue
		}
		if !errors.Is(readErr, pgx.ErrNoRows) {
			return result, workerStoreFailure(readErr)
		}
		raw, marshalErr := json.Marshal([]ports.WorkerLibraryImport{asset})
		if marshalErr != nil {
			return result, marshalErr
		}
		ids, insertErr := queries.InsertWorkerLibraryAssets(ctx, raw)
		if insertErr != nil {
			return result, workerStoreFailure(insertErr)
		}
		if len(ids) != 1 {
			return result, errors.New("no result")
		}
		result.Created = append(result.Created, ids[0])
	}
	if err = tx.Commit(ctx); err != nil {
		return result, workerStoreFailure(err)
	}
	return result, nil
}

// PatchWorkerLibraryAssets 在ctx下独立提交原分组UPDATE；显式清空字段通过Set标志区分，不改变checksum或上传标识。
func (s *IdentityStore) PatchWorkerLibraryAssets(ctx context.Context, ids []string, patch ports.WorkerLibraryPatch) error {
	if len(ids) == 0 {
		return nil
	}
	arguments := []any{ids}
	fields := []string{}
	add := func(field string, value any) {
		arguments = append(arguments, value)
		fields = append(fields, fmt.Sprintf(`"%s"=$%d`, field, len(arguments)))
	}
	if patch.Offline != nil {
		add("isOffline", *patch.Offline)
	}
	if patch.SetDeletedAt {
		add("deletedAt", patch.DeletedAt)
	}
	if patch.SetContentChecksum {
		add("contentChecksum", patch.ContentChecksum)
	}
	if patch.UpdatedAt != nil {
		add("updatedAt", *patch.UpdatedAt)
	}
	if len(fields) == 0 {
		return errors.New("empty worker library update")
	}
	return s.withWorkerLibrarySources(ctx, ids, func(tx pgx.Tx, active []string) error {
		arguments[0] = active
		_, err := tx.Exec(ctx, `UPDATE asset SET `+strings.Join(fields, ",")+` WHERE id=ANY($1::uuid[])`, arguments...)
		return workerStoreFailure(err)
	})
}

// SetWorkerLibraryAssetChecksum 保留原单资产update同值id赋值，nil表示撤销指纹，空bytea仍是有效非NULL值。
func (s *IdentityStore) SetWorkerLibraryAssetChecksum(ctx context.Context, id string, checksum []byte) error {
	return s.withWorkerLibrarySources(ctx, []string{id}, func(tx pgx.Tx, ids []string) error {
		return workerStoreFailure(s.queries.WithTx(tx).SetWorkerLibraryAssetChecksum(ctx, sqlcgen.SetWorkerLibraryAssetChecksumParams{ID: ids[0], Checksum: checksum}))
	})
}

// MarkWorkerLibraryDeleted 独立软标记库全部资产；后续只生产deleteOnDisk:false，不删除原片。
func (s *IdentityStore) MarkWorkerLibraryDeleted(ctx context.Context, library string, now time.Time) error {
	return workerStoreFailure(s.queries.MarkWorkerLibraryDeleted(ctx, sqlcgen.MarkWorkerLibraryDeletedParams{LibraryID: library, Now: now}))
}

// DeleteWorkerLibrary 只在调用者原资产流为空后移除库行，外键错误原样传播。
func (s *IdentityStore) DeleteWorkerLibrary(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.DeleteWorkerLibrary(ctx, id))
}

// RemoveWorkerLibraryAsset 仅执行原登记DELETE，数据库维护版本引用与审计，外部原片无写入。
func (s *IdentityStore) RemoveWorkerLibraryAsset(ctx context.Context, id string) error {
	return s.withWorkerLibrarySources(ctx, []string{id}, func(tx pgx.Tx, ids []string) error {
		return workerStoreFailure(s.queries.WithTx(tx).RemoveWorkerLibraryAsset(ctx, ids[0]))
	})
}

// RefreshWorkerLibrary 在ctx下保存原毫秒refreshedAt，库并发消失保留no-result错误。
func (s *IdentityStore) RefreshWorkerLibrary(ctx context.Context, id string, now time.Time) error {
	_, err := s.queries.RefreshWorkerLibrary(ctx, sqlcgen.RefreshWorkerLibraryParams{ID: id, Now: now})
	return workerStoreFailure(err)
}

// OfflineWorkerLibraryOutsideScope 保留原单连接游标事务、10000批次和并发isOffline守卫，match只读且错误终止事务。
func (s *IdentityStore) OfflineWorkerLibraryOutsideScope(ctx context.Context, library string, match func(string) (bool, error), now time.Time) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if _, err = tx.Exec(ctx, `DECLARE offline_check NO SCROLL CURSOR FOR SELECT id,"originalPath" FROM asset WHERE "libraryId"=$1 AND "isOffline"=false AND "isExternal"=true`, library); err != nil {
		return 0, workerStoreFailure(err)
	}
	var count int64
	for {
		rows, fetchErr := tx.Query(ctx, `FETCH 10000 FROM offline_check`)
		if fetchErr != nil {
			return count, workerStoreFailure(fetchErr)
		}
		ids := []string{}
		fetched := 0
		for rows.Next() {
			var id, path string
			if err = rows.Scan(&id, &path); err != nil {
				rows.Close()
				return count, workerStoreFailure(err)
			}
			fetched++
			inside, matchErr := match(path)
			if matchErr != nil {
				rows.Close()
				return count, matchErr
			}
			if !inside {
				ids = append(ids, id)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return count, workerStoreFailure(err)
		}
		if fetched == 0 {
			break
		}
		if len(ids) > 0 {
			active, cause := workerLibrarySourceIDs(ctx, tx, ids)
			if cause != nil {
				return count, cause
			}
			if len(active) == 0 {
				continue
			}
			tag, updateErr := tx.Exec(ctx, `UPDATE asset SET "isOffline"=true,"deletedAt"=$2 WHERE id=ANY($1::uuid[])AND "isOffline"=false`, active, now)
			if updateErr != nil {
				return count, workerStoreFailure(updateErr)
			}
			count += tag.RowsAffected()
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return count, workerStoreFailure(err)
	}
	return count, nil
}

// WorkerLibraryContentHashes 空ids不查库；JSON保持原缓存字段类型，不能把字符串published当成布尔值。
func (s *IdentityStore) WorkerLibraryContentHashes(ctx context.Context, ids []string) (map[string]json.RawMessage, error) {
	result := map[string]json.RawMessage{}
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := s.queries.WorkerLibraryContentHashes(ctx, ids)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	for _, row := range rows {
		result[row.AssetId] = row.Value
	}
	return result, nil
}

// SaveWorkerLibraryContentHash 单条原upsertMetadata，保留同步触发器，value必须来自实际稳定文件哈希。
func (s *IdentityStore) SaveWorkerLibraryContentHash(ctx context.Context, id string, value json.RawMessage) error {
	return workerStoreFailure(s.queries.SaveWorkerLibraryContentHash(ctx, sqlcgen.SaveWorkerLibraryContentHashParams{AssetID: id, Value: value}))
}

var _ ports.WorkerLibraryStore = (*IdentityStore)(nil)

// workerLibraryRetainedOriginals 保护已经显式 COW 的云端版本，不让外部源扫描覆盖或unlink已保留的内容。
// 无内容表的旧隔离库保持原行为；单纯索引/首次引用 revision=1 不改变外部库同步规则。
func (s *IdentityStore) workerLibraryRetainedOriginals(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	var installed bool
	if err := s.pool.QueryRow(ctx, `SELECT to_regclass('public.fork_asset_version') IS NOT NULL`).Scan(&installed); err != nil {
		return nil, err
	}
	if !installed {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT "assetId"::text FROM fork_asset_version WHERE "assetId"=ANY($1::uuid[]) AND current AND revision>1`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// workerLibrarySourceIDs 先按固定顺序持有资产锁，再在新语句快照重核版本，避免扫描与 COW 并发覆盖。
func workerLibrarySourceIDs(ctx context.Context, tx pgx.Tx, ids []string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id::text FROM asset WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE`, ids)
	if err != nil {
		return nil, err
	}
	locked := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		locked = append(locked, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var installed bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('public.fork_asset_version') IS NOT NULL`).Scan(&installed); err != nil {
		return nil, err
	}
	if !installed {
		return locked, nil
	}
	rows, err = tx.Query(ctx, `SELECT a.id::text FROM asset a WHERE a.id=ANY($1::uuid[]) AND NOT EXISTS(SELECT 1 FROM fork_asset_version v WHERE v."assetId"=a.id AND v.current AND v.revision>1)`, locked)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// withWorkerLibrarySources 只在锁定且尚未切换到独立云端内容的源上运行原同步写入。
func (s *IdentityStore) withWorkerLibrarySources(ctx context.Context, ids []string, apply func(pgx.Tx, []string) error) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	active, err := workerLibrarySourceIDs(ctx, tx, ids)
	if err != nil {
		return err
	}
	if len(active) == 0 {
		return nil
	}
	if err = apply(tx, active); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// retainedLibraryPaths 保留已经应用 COW 的外部源身份，防止目录重扫把旧原片再次导入。
// 发布和 COW 共用 851 锁，使预先读取过文件的导入任务也必须重新核对。
func retainedLibraryPaths(ctx context.Context, db sqlcgen.DBTX, library string, paths []string) (map[string]string, error) {
	result := map[string]string{}
	var available bool
	if err := db.QueryRow(ctx, `SELECT to_regclass('public.fork_asset_version') IS NOT NULL`).Scan(&available); err != nil {
		return nil, err
	}
	if !available {
		return result, nil
	}
	rows, err := db.Query(ctx, `SELECT a."backupOriginalPath",a.id FROM asset a WHERE a."libraryId"=$1::uuid AND a."backupOriginalPath"=ANY($2::text[]) AND EXISTS(SELECT 1 FROM fork_asset_version v WHERE v."assetId"=a.id AND v.current AND v.revision>1)`, library, paths)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var path, id string
		if err = rows.Scan(&path, &id); err != nil {
			return nil, err
		}
		result[path] = id
	}
	return result, rows.Err()
}

// WorkerLibraryWatchAssets 先等待日期发布事务释放资产锁，再用新快照读取发布凭据。
// 只锁本批显式路径，提交后才做文件 I/O，旧记录或不完整状态仍按外部变更刷新。
func (s *IdentityStore) WorkerLibraryWatchAssets(ctx context.Context, library string, paths []string) ([]ports.LibraryWatchAsset, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id::text FROM asset WHERE "libraryId"=$1 AND "isExternal" IS TRUE AND "backupChecksum" IS NULL AND "originalPath"=ANY($2::text[]) ORDER BY id FOR SHARE`, library, paths)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, tx.Commit(ctx)
	}
	rows, err = tx.Query(ctx, `SELECT a.id::text,a."originalPath",
 COALESCE(m.value->>'publishedSignature',''),a."contentChecksum"
 FROM asset a LEFT JOIN asset_metadata m ON m."assetId"=a.id AND m.key='fork.timeline-date-freeze'
 AND a.status='active' AND NOT a."isOffline" AND a."deletedAt" IS NULL
 AND m.value->>'phase'='embedded' AND m.value#>>'{plan,afterChecksum}'=encode(a."contentChecksum",'hex')
 WHERE a.id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	assets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ports.LibraryWatchAsset])
	if err != nil {
		return nil, err
	}
	return assets, tx.Commit(ctx)
}
