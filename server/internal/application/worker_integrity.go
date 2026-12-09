package application

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"iter"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/text/unicode/norm"
)

const workerIntegrityBatchSize = 10000

// WorkerIntegrity 迁移原10个integrityCheck主体，所有资源借用装配层；只按明确报告删除无引用文件。
type WorkerIntegrity struct {
	store  ports.WorkerIntegrityStore
	files  ports.WorkerIntegrityFiles
	jobs   ports.WorkerIntegrityJobs
	events ports.WorkerIntegrityEvents
	config ports.WorkerIntegrityConfig
	root   func(string) string
	clock  func() time.Time
}

// NewWorkerIntegrity 借用真实store/files/jobs/events/config，root返回原StorageFolder绝对根，clock默认当前时间。
// 构造不扫描、不消费队列；关闭顺序由角色拥有者在在途任务退出后回收依赖。
func NewWorkerIntegrity(store ports.WorkerIntegrityStore, files ports.WorkerIntegrityFiles, jobs ports.WorkerIntegrityJobs, events ports.WorkerIntegrityEvents, config ports.WorkerIntegrityConfig, root func(string) string, clock func() time.Time) *WorkerIntegrity {
	if clock == nil {
		clock = time.Now
	}
	return &WorkerIntegrity{store, files, jobs, events, config, root, clock}
}

// WorkerIntegrityPolicy 从ctx下角色共享缓存读取原限时毫秒/比例，不另外保存默认值或读媒体。
func (s *ServerInfo) WorkerIntegrityPolicy(ctx context.Context) (ports.WorkerIntegrityPolicy, error) {
	value, err := s.WorkerConfiguration(ctx, true)
	if err != nil {
		return ports.WorkerIntegrityPolicy{}, err
	}
	limit, ok := configValue(value, "integrityChecks", "checksumFiles", "timeLimit").(float64)
	percentage, valid := configValue(value, "integrityChecks", "checksumFiles", "percentageLimit").(float64)
	if !ok || !valid {
		return ports.WorkerIntegrityPolicy{}, errors.New("invalid integrity checksum configuration")
	}
	return ports.WorkerIntegrityPolicy{TimeLimitMS: limit, PercentageLimit: percentage}, nil
}

// HandleWorkerJob 在ctx下路由原10个作业；只接受integrityCheck，不把未知作业或未实现主体当成功。
func (s *WorkerIntegrity) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "integrityCheck" {
		return "", errors.New("unsupported integrity worker queue")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data struct {
		RefreshOnly json.RawMessage             `json:"refreshOnly"`
		Type        json.RawMessage             `json:"type"`
		Paths       []string                    `json:"paths"`
		Items       []ports.WorkerIntegrityItem `json:"items"`
		Reports     []ports.WorkerIntegrityItem `json:"reports"`
	}
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	var err error
	switch job.Name {
	case "IntegrityUntrackedFilesQueueAll":
		err = s.queueUntracked(ctx, domain.JSONTruthy(data.RefreshOnly))
	case "IntegrityUntrackedFiles":
		var kind string
		_ = json.Unmarshal(data.Type, &kind)
		err = s.untracked(ctx, kind, data.Paths)
	case "IntegrityUntrackedRefresh":
		err = s.refreshUntracked(ctx, data.Items)
	case "IntegrityMissingFilesQueueAll":
		err = s.queueMissing(ctx, domain.JSONTruthy(data.RefreshOnly))
	case "IntegrityMissingFiles":
		err = s.missing(ctx, data.Items)
	case "IntegrityMissingFilesRefresh":
		err = s.refreshMissing(ctx, data.Items)
	case "IntegrityChecksumFiles":
		err = s.checksums(ctx, domain.JSONTruthy(data.RefreshOnly))
	case "IntegrityChecksumFilesRefresh":
		err = s.refreshChecksums(ctx, data.Items)
	case "IntegrityDeleteReportType":
		err = s.queueDelete(ctx, data.Type)
	case "IntegrityDeleteReports":
		err = s.deleteReports(ctx, data.Reports)
	default:
		return "", errors.New("unsupported integrity worker job")
	}
	if err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}

// workerIntegrityBatches 以原10000上限流式读取items，每个批次独立提交；读取或消费失败立即停止并释放迭代器。
func workerIntegrityBatches[T any](items iter.Seq2[T, error], consume func([]T) error) error {
	batch := make([]T, 0, workerIntegrityBatchSize)
	for item, err := range items {
		if err != nil {
			return err
		}
		batch = append(batch, item)
		if len(batch) == workerIntegrityBatchSize {
			if err = consume(batch); err != nil {
				return err
			}
			batch = make([]T, 0, workerIntegrityBatchSize)
		}
	}
	if len(batch) > 0 {
		return consume(batch)
	}
	return nil
}

// queuePayload 在ctx下按原name投递一次JSON信封，返回序列化/Redis错误；无额外jobId或重试。
func (s *WorkerIntegrity) queuePayload(ctx context.Context, name string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.jobs.QueueWorkerIntegrity(ctx, name, raw)
}

// queueRefresh 在ctx下保留原报告流和checksum可选字段；三种refresh均用不同原作业名，不把所有引用塞进JSON。
func (s *WorkerIntegrity) queueRefresh(ctx context.Context, kind, name string, checksum bool) error {
	return workerIntegrityBatches(s.store.WorkerIntegrityReports(ctx, kind, checksum), func(items []ports.WorkerIntegrityItem) error {
		projected := make([]map[string]any, len(items))
		for i, item := range items {
			projected[i] = map[string]any{"reportId": item.ReportID, "path": item.Path}
			if checksum && item.Checksum != nil {
				projected[i]["checksum"] = *item.Checksum
			}
		}
		return s.queuePayload(ctx, name, map[string]any{"items": projected})
	})
}

// queueUntracked 始终先refresh旧报告；refreshOnly才跳过walk，asset三根必须先于thumbs流。
func (s *WorkerIntegrity) queueUntracked(ctx context.Context, refreshOnly bool) error {
	if err := s.queueRefresh(ctx, "untracked_file", "IntegrityUntrackedRefresh", false); err != nil {
		return err
	}
	if refreshOnly {
		return nil
	}
	for _, group := range []struct {
		kind    string
		folders []string
	}{{"asset", []string{"encoded-video", "library", "upload"}}, {"asset_file", []string{"thumbs"}}} {
		roots := make([]string, len(group.folders))
		for i, folder := range group.folders {
			roots[i] = s.root(folder)
		}
		for paths, err := range s.files.WalkWorkerIntegrity(ctx, roots, workerIntegrityBatchSize) {
			if err != nil {
				return err
			}
			if err = s.queuePayload(ctx, "IntegrityUntrackedFiles", map[string]any{"type": group.kind, "paths": paths}); err != nil {
				return err
			}
		}
	}
	return nil
}

// untracked 按原原文/NFC/NFD三形态查引用，最后只对输入原文去重并按NFC匹配；人物缩略图总参与。
func (s *WorkerIntegrity) untracked(ctx context.Context, kind string, paths []string) error {
	lookup := []string{}
	seen := map[string]bool{}
	for _, path := range paths {
		for _, v := range []string{path, norm.NFC.String(path), norm.NFD.String(path)} {
			if !seen[v] {
				seen[v] = true
				lookup = append(lookup, v)
			}
		}
	}
	tracked := map[string]bool{}
	var known []string
	var err error
	if kind == "asset" {
		known, err = s.store.WorkerIntegrityAssetPaths(ctx, lookup)
	} else {
		known, err = s.store.WorkerIntegrityFilePaths(ctx, lookup)
	}
	if err != nil {
		return err
	}
	for _, path := range known {
		tracked[norm.NFC.String(path)] = true
	}
	people, err := s.store.WorkerIntegrityPersonPaths(ctx, lookup)
	if err != nil {
		return err
	}
	for _, path := range people {
		tracked[norm.NFC.String(path)] = true
	}
	writes := []ports.WorkerIntegrityReportWrite{}
	seen = map[string]bool{}
	for _, path := range paths {
		if !seen[path] && !tracked[norm.NFC.String(path)] {
			writes = append(writes, ports.WorkerIntegrityReportWrite{Type: "untracked_file", Path: path})
		}
		seen[path] = true
	}
	if len(writes) == 0 {
		return nil
	}
	return s.store.CreateWorkerIntegrityReports(ctx, writes)
}

// workerIntegrityParallel 固定输入索引并等待本批全部工作，不用完成先后打乱原Promise.all结果顺序。
func workerIntegrityParallel[T any, R any](items []T, fn func(T) R) []R {
	out := make([]R, len(items))
	var pending sync.WaitGroup
	pending.Add(len(items))
	for i, item := range items {
		go func() { defer pending.Done(); out[i] = fn(item) }()
	}
	pending.Wait()
	return out
}

// refreshUntracked 在ctx下先重查全部引用，只有仍无引用的路径才stat；任何stat失败都沿原规则删除过期报告。
func (s *WorkerIntegrity) refreshUntracked(ctx context.Context, items []ports.WorkerIntegrityItem) error {
	tracked := map[string]bool{}
	if len(items) > 0 {
		paths := make([]string, len(items))
		for i, item := range items {
			paths[i] = item.Path
		}
		rows, err := s.store.WorkerIntegrityTrackedPaths(ctx, paths)
		if err != nil {
			return err
		}
		for _, path := range rows {
			tracked[path] = true
		}
	}
	ids := workerIntegrityParallel(items, func(item ports.WorkerIntegrityItem) *string {
		if tracked[item.Path] || s.files.StatWorkerIntegrity(ctx, item.Path) != nil {
			return item.ReportID
		}
		return nil
	})
	return s.removeReports(ctx, ids)
}

// queueMissing 在ctx下默认只扫描未删除原片与全部派生行；refreshOnly才刷新旧报告，不能合并两种范围。
func (s *WorkerIntegrity) queueMissing(ctx context.Context, refreshOnly bool) error {
	if refreshOnly {
		return s.queueRefresh(ctx, "missing_file", "IntegrityMissingFilesRefresh", false)
	}
	return workerIntegrityBatches(s.store.WorkerIntegrityMissingPaths(ctx), func(items []ports.WorkerIntegrityItem) error {
		rows := make([]map[string]any, len(items))
		for i, item := range items {
			rows[i] = map[string]any{"path": item.Path, "assetId": item.AssetID, "fileAssetId": item.FileAssetID, "reportId": item.ReportID}
		}
		return s.queuePayload(ctx, "IntegrityMissingFiles", map[string]any{"items": rows})
	})
}

// missing 在ctx下先并行stat，再独立删除已恢复报告、upsert缺失报告；失败不能回滚前面的删除。
func (s *WorkerIntegrity) missing(ctx context.Context, items []ports.WorkerIntegrityItem) error {
	exists := workerIntegrityParallel(items, func(item ports.WorkerIntegrityItem) bool { return s.files.StatWorkerIntegrity(ctx, item.Path) == nil })
	ids := []*string{}
	writes := []ports.WorkerIntegrityReportWrite{}
	for i, item := range items {
		if exists[i] {
			ids = append(ids, item.ReportID)
		} else {
			writes = append(writes, ports.WorkerIntegrityReportWrite{Type: "missing_file", Path: item.Path, AssetID: item.AssetID, FileAssetID: item.FileAssetID})
		}
	}
	if err := s.removeReports(ctx, ids); err != nil {
		return err
	}
	if len(writes) == 0 {
		return nil
	}
	return s.store.CreateWorkerIntegrityReports(ctx, writes)
}

// refreshMissing 在ctx下删除stat成功的报告，目录也视为存在；stat的任意错误保留报告。
func (s *WorkerIntegrity) refreshMissing(ctx context.Context, items []ports.WorkerIntegrityItem) error {
	return s.removeReports(ctx, workerIntegrityParallel(items, func(item ports.WorkerIntegrityItem) *string {
		if s.files.StatWorkerIntegrity(ctx, item.Path) == nil {
			return item.ReportID
		}
		return nil
	}))
}

// removeReports 只将原filter(Boolean)留下的非空报告id交给一次DELETE，空集合不触发SQL语句级事件。
func (s *WorkerIntegrity) removeReports(ctx context.Context, ids []*string) error {
	values := []string{}
	for _, id := range ids {
		if id != nil && *id != "" {
			values = append(values, *id)
		}
	}
	if len(values) == 0 {
		return nil
	}
	return s.store.DeleteWorkerIntegrityReports(ctx, values)
}

// checkChecksum 保留原catch边界：报告删除SQL失败也会转为checksum报告；ENOENT时再删报告失败则向上抛出。
func (s *WorkerIntegrity) checkChecksum(ctx context.Context, asset ports.WorkerIntegrityChecksumAsset) error {
	digest, err := s.files.HashWorkerIntegrity(ctx, asset.Path)
	if err == nil {
		if bytes.Equal(asset.Checksum, digest) {
			if asset.ReportID != nil {
				err = s.store.DeleteWorkerIntegrityReports(ctx, []string{*asset.ReportID})
			}
		} else {
			err = errors.New("File failed checksum")
		}
	}
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if asset.ReportID != nil {
			return s.store.DeleteWorkerIntegrityReports(ctx, []string{*asset.ReportID})
		}
		return nil
	}
	// 原主体在报告创建前记录警告；只保存资产标识，不把原片路径或内容写入日志。
	slog.Warn("Integrity checksum verification failed", "asset_id", asset.AssetID)
	return s.store.CreateWorkerIntegrityReports(ctx, []ports.WorkerIntegrityReportWrite{{Type: "checksum_mismatch", Path: asset.Path, AssetID: &asset.AssetID}})
}

// checksums 在ctx下扫描内部未删资产，按原全部资产分母与严格>条件停止，checkpoint日期包含式读取并以{}结束全扫。
func (s *WorkerIntegrity) checksums(ctx context.Context, refreshOnly bool) error {
	if refreshOnly {
		return s.queueRefresh(ctx, "checksum_mismatch", "IntegrityChecksumFilesRefresh", true)
	}
	policy, err := s.config.WorkerIntegrityPolicy(ctx)
	if err != nil {
		return err
	}
	started := s.clock().UnixMilli()
	count, err := s.store.WorkerIntegrityAssetCount(ctx)
	if err != nil {
		return err
	}
	checkpoint, err := s.store.WorkerIntegrityCheckpoint(ctx)
	if err != nil {
		return err
	}
	var point struct {
		Date *string `json:"date"`
	}
	if len(checkpoint) > 0 {
		if err = json.Unmarshal(checkpoint, &point); err != nil {
			return err
		}
	}
	var marker *time.Time
	if point.Date != nil && *point.Date != "" {
		value, e := time.Parse(time.RFC3339Nano, *point.Date)
		if e != nil {
			return errors.New("Invalid time value")
		}
		marker = &value
	}
	processed := int64(0)
	var last *time.Time
	for asset, e := range s.store.WorkerIntegrityChecksumAssets(ctx, marker) {
		if e != nil {
			return e
		}
		if err = s.checkChecksum(ctx, asset); err != nil {
			return err
		}
		processed++
		if float64(s.clock().UnixMilli()) > float64(started)+policy.TimeLimitMS || float64(processed) > float64(count)*policy.PercentageLimit {
			value := asset.CreatedAt.Truncate(time.Millisecond)
			last = &value
			break
		}
	}
	return s.store.SaveWorkerIntegrityCheckpoint(ctx, last)
}

// refreshChecksums 在ctx下重读真实SHA1；无checksum或ENOENT删报告，其他流错误仍比较已读部分hash，保持原行为。
func (s *WorkerIntegrity) refreshChecksums(ctx context.Context, items []ports.WorkerIntegrityItem) error {
	ids := workerIntegrityParallel(items, func(item ports.WorkerIntegrityItem) *string {
		if item.Checksum == nil || *item.Checksum == "" {
			return item.ReportID
		}
		digest, err := s.files.HashWorkerIntegrity(ctx, item.Path)
		if errors.Is(err, os.ErrNotExist) {
			return item.ReportID
		}
		expected, _ := hex.DecodeString(*item.Checksum)
		if bytes.Equal(expected, digest) {
			return item.ReportID
		}
		return nil
	})
	return s.removeReports(ctx, ids)
}

// queueDelete 保留原按报告类型选择property的循环；一行有双引用会进入两批，不擅自排重或省略null过滤。
func (s *WorkerIntegrity) queueDelete(ctx context.Context, raw json.RawMessage) error {
	var kind *string
	if len(raw) > 0 && string(raw) != "null" {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		kind = &value
	}
	properties := []string{"", "assetId", "fileAssetId"}
	if kind != nil {
		switch *kind {
		case "checksum_mismatch":
			properties = []string{"assetId"}
		case "missing_file":
			properties = []string{"assetId", "fileAssetId"}
		case "untracked_file":
			properties = []string{""}
		}
	}
	// 显式null仍执行原type=null过滤，不能跳过SQL而隐藏读取故障；缺失才省略过滤。
	for _, property := range properties {
		if err := workerIntegrityBatches(s.store.WorkerIntegrityDeleteCandidates(ctx, property, kind, len(raw) > 0), func(items []ports.WorkerIntegrityItem) error {
			rows := make([]map[string]any, len(items))
			for i, item := range items {
				rows[i] = map[string]any{"id": item.ID, "path": item.Path, "assetId": item.AssetID, "fileAssetId": item.FileAssetID}
			}
			return s.queuePayload(ctx, "IntegrityDeleteReports", map[string]any{"reports": rows})
		}); err != nil {
			return err
		}
	}
	return nil
}

// deleteReports 在ctx下按原资产→派生→路径三组独立提交；双引用报告仍走两组，unlink错误沿原规则吞掉。
func (s *WorkerIntegrity) deleteReports(ctx context.Context, reports []ports.WorkerIntegrityItem) error {
	byAsset, byFile, byPath := []ports.WorkerIntegrityItem{}, []ports.WorkerIntegrityItem{}, []ports.WorkerIntegrityItem{}
	for _, row := range reports {
		a, f := row.AssetID != nil && *row.AssetID != "", row.FileAssetID != nil && *row.FileAssetID != ""
		if a {
			byAsset = append(byAsset, row)
		}
		if f {
			byFile = append(byFile, row)
		}
		if !a && !f {
			byPath = append(byPath, row)
		}
	}
	if len(byAsset) > 0 {
		ids, reportIDs := []string{}, []string{}
		for _, row := range byAsset {
			ids = append(ids, *row.AssetID)
			reportIDs = append(reportIDs, row.ID)
		}
		if err := s.store.TrashWorkerIntegrityAssets(ctx, ids, s.clock()); err != nil {
			return err
		}
		if err := s.events.WorkerIntegrityAssetsTrashed(ctx, ids); err != nil {
			return err
		}
		if err := s.store.DeleteWorkerIntegrityReports(ctx, reportIDs); err != nil {
			return err
		}
	}
	if len(byFile) > 0 {
		ids := make([]string, len(byFile))
		for i, row := range byFile {
			ids[i] = *row.FileAssetID
		}
		if err := s.store.DeleteWorkerIntegrityAssetFiles(ctx, ids); err != nil {
			return err
		}
	}
	if len(byPath) > 0 {
		paths, ids := make([]string, len(byPath)), make([]string, len(byPath))
		for i, row := range byPath {
			paths[i] = row.Path
			ids[i] = row.ID
		}
		rows, err := s.store.WorkerIntegrityTrackedPaths(ctx, paths)
		if err != nil {
			return err
		}
		tracked := map[string]bool{}
		for _, path := range rows {
			tracked[path] = true
		}
		workerIntegrityParallel(byPath, func(row ports.WorkerIntegrityItem) bool {
			if !tracked[row.Path] {
				_ = s.files.UnlinkWorkerIntegrity(ctx, row.Path)
			}
			return true
		})
		if err = s.store.DeleteWorkerIntegrityReports(ctx, ids); err != nil {
			return err
		}
	}
	return nil
}
