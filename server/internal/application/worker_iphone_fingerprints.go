package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"syscall"
)

// workerIphoneFingerprintBudget 保留原8GiB共享预算；超过预算的首个文件独占批次，不缩小测试或生产常量。
const workerIphoneFingerprintBudget int64 = 8 * 1024 * 1024 * 1024

// WorkerIphoneFingerprints 完整迁移原runBatch和接续协调，借用真实存储/只读文件/原队列；停止只在波次边界生效。
type WorkerIphoneFingerprints struct {
	store       ports.WorkerIphoneFingerprintStore
	files       ports.WorkerIphoneFingerprintFiles
	queue       ports.IphonePreparationQueue
	library     func() (*string, error)
	concurrency int
	stopping    atomic.Bool
}

// NewWorkerIphoneFingerprints 校验原唯一允许的1/2并发；library按原执行时机校验备份环境，构造不建任务。
func NewWorkerIphoneFingerprints(store ports.WorkerIphoneFingerprintStore, files ports.WorkerIphoneFingerprintFiles, queue ports.IphonePreparationQueue, library func() (*string, error), concurrency int) (*WorkerIphoneFingerprints, error) {
	if store == nil || files == nil || queue == nil || library == nil {
		return nil, errors.New("fingerprint worker dependencies required")
	}
	if concurrency != 1 && concurrency != 2 {
		return nil, errors.New("Invalid iPhone fingerprint concurrency")
	}
	return &WorkerIphoneFingerprints{store: store, files: files, queue: queue, library: library, concurrency: concurrency}, nil
}

// Stop 标记原stopping；不取消正在读取的文件，不清空已完成的数据库指纹或Redis控制记录。
func (s *WorkerIphoneFingerprints) Stop() { s.stopping.Store(true) }

// workerIphoneFingerprintError 只允许原安全错误白名单，不把路径、SQL或底层cause写入持久失败原因。
func workerIphoneFingerprintError(err error) string {
	for _, item := range []struct {
		error
		code string
	}{{syscall.ENOENT, "ENOENT"}, {syscall.EACCES, "EACCES"}, {syscall.EIO, "EIO"}} {
		if errors.Is(err, item.error) {
			return item.code
		}
	}
	for _, code := range []string{"ENOENT", "EACCES", "EIO", "FILE_CHANGED", "ASSET_CHANGED", "FILE_TOO_LARGE", "NOT_REGULAR_FILE", "INVALID_BATCH"} {
		if err != nil && err.Error() == code {
			return code
		}
	}
	return "PREPARATION_FAILED"
}

// prepare 先校验预算快照，再真实流式hash并比较size/mtime/inode，最后以原updateId乐观提交；失败不覆盖指纹。
func (s *WorkerIphoneFingerprints) prepare(ctx context.Context, library string, row ports.WorkerIphoneFingerprintCandidate, size int64) (int64, error) {
	before, err := s.files.StatWorkerIphoneFingerprint(ctx, row.OriginalPath)
	if err != nil {
		return 0, err
	}
	if !before.Regular || before.Size != size {
		return 0, errors.New("FILE_CHANGED")
	}
	checksum, err := s.files.HashWorkerIphoneFingerprint(ctx, row.OriginalPath)
	if err != nil {
		return 0, err
	}
	after, err := s.files.StatWorkerIphoneFingerprint(ctx, row.OriginalPath)
	if err != nil {
		return 0, err
	}
	if before.Size != after.Size || before.MtimeMS != after.MtimeMS || before.Inode != after.Inode {
		return 0, errors.New("FILE_CHANGED")
	}
	updated, err := s.store.PublishWorkerIphoneFingerprint(ctx, library, row, checksum)
	if err != nil {
		return 0, err
	}
	if !updated {
		return 0, errors.New("ASSET_CHANGED")
	}
	return before.Size, nil
}

// RunBatch 按原最多两文件波次和8GiB预算执行；Promise.allSettled语义保留成功同伴及其真实字节。
func (s *WorkerIphoneFingerprints) RunBatch(ctx context.Context, job ports.WorkerIphoneFingerprintJob) (progress ports.WorkerIphoneFingerprintProgress, err error) {
	defer func() {
		if err != nil {
			progress.ErrorCode = workerIphoneFingerprintError(err)
			if update := job.UpdateWorkerIphoneFingerprintProgress(ctx, progress); update != nil {
				err = update
				return
			}
			slog.Error("IphoneBackupBatch", "completed", progress.Completed, "bytes", progress.Bytes, "errorCode", progress.ErrorCode)
			err = errors.New(progress.ErrorCode)
		}
	}()
	var data struct {
		LibraryID string          `json:"libraryId"`
		Limit     json.RawMessage `json:"limit"`
	}
	var limit float64
	library, configErr := s.library()
	if configErr != nil {
		return progress, configErr
	}
	// 原备份已配置时读取null.libraryId抛普通属性错误，白名单映射为PREPARATION_FAILED；未配库仍先返回INVALID_BATCH。
	if library != nil && bytes.Equal(bytes.TrimSpace(job.WorkerIphoneFingerprintData()), []byte("null")) {
		return progress, errors.New("PREPARATION_FAILED")
	}
	if json.Unmarshal(job.WorkerIphoneFingerprintData(), &data) != nil || library == nil || *library != data.LibraryID || json.Unmarshal(data.Limit, &limit) != nil || len(data.Limit) == 0 || string(data.Limit) == "null" || math.Trunc(limit) != limit || limit < 1 || limit > 5000 {
		return progress, errors.New("INVALID_BATCH")
	}
	rows, err := s.store.WorkerIphoneFingerprintCandidates(ctx, *library, int(limit))
	if err != nil {
		return progress, err
	}
	for offset := 0; offset < len(rows); offset += s.concurrency {
		if s.stopping.Load() {
			progress.Reason = "paused"
			break
		}
		paused, pauseErr := s.queue.Paused(ctx)
		if pauseErr != nil {
			return progress, pauseErr
		}
		if s.stopping.Load() || paused {
			progress.Reason = "paused"
			break
		}
		type item struct {
			row  ports.WorkerIphoneFingerprintCandidate
			size int64
		}
		wave := []item{}
		reserved := progress.Bytes
		end := min(offset+s.concurrency, len(rows))
		for _, row := range rows[offset:end] {
			progress.CurrentAssetID = row.ID
			stat, statErr := s.files.StatWorkerIphoneFingerprint(ctx, row.OriginalPath)
			if statErr != nil {
				return progress, statErr
			}
			if !stat.Regular {
				return progress, errors.New("NOT_REGULAR_FILE")
			}
			if stat.Size > workerIphoneFingerprintBudget {
				progress.Reason = "budget"
				if progress.Completed == 0 && len(wave) == 0 {
					wave = append(wave, item{row, stat.Size})
				}
				break
			}
			if reserved+stat.Size > workerIphoneFingerprintBudget {
				progress.Reason = "budget"
				break
			}
			reserved += stat.Size
			wave = append(wave, item{row, stat.Size})
		}
		if len(wave) == 0 {
			break
		}
		progress.CurrentAssetID = wave[0].row.ID
		if err = job.UpdateWorkerIphoneFingerprintProgress(ctx, progress); err != nil {
			return progress, err
		}
		type result struct {
			bytes int64
			err   error
		}
		outcomes := make([]result, len(wave))
		var pending sync.WaitGroup
		for i, entry := range wave {
			pending.Add(1)
			go func(i int, entry item) {
				defer pending.Done()
				outcomes[i].bytes, outcomes[i].err = s.prepare(ctx, *library, entry.row, entry.size)
			}(i, entry)
		}
		pending.Wait()
		failure := -1
		for i, outcome := range outcomes {
			if outcome.err == nil {
				progress.Bytes += outcome.bytes
				progress.Completed++
			} else if failure < 0 {
				failure = i
			}
		}
		if failure >= 0 {
			progress.Reason = ""
			progress.CurrentAssetID = wave[failure].row.ID
			return progress, outcomes[failure].err
		}
		progress.CurrentAssetID = ""
		if err = job.UpdateWorkerIphoneFingerprintProgress(ctx, progress); err != nil {
			return progress, err
		}
		if progress.Reason == "budget" {
			break
		}
	}
	if progress.Reason == "" {
		progress.Reason = "limit"
		if len(rows) < int(limit) {
			progress.Reason = "complete"
		}
	}
	progress.CurrentAssetID = ""
	if err = job.UpdateWorkerIphoneFingerprintProgress(ctx, progress); err != nil {
		return progress, err
	}
	slog.Info("IphoneBackupBatch", "completed", progress.Completed, "bytes", progress.Bytes, "concurrency", s.concurrency, "reason", progress.Reason)
	return progress, nil
}

// ContinuePreparation 在原852锁中只接续已授权模式；暂停、失败和任何未完成任务均原样保留，不自动重试。
func (s *WorkerIphoneFingerprints) ContinuePreparation(ctx context.Context) error {
	library, err := s.library()
	if err != nil {
		return err
	}
	if s.stopping.Load() || library == nil || !s.queue.Enabled() {
		return nil
	}
	return s.store.WithIphonePreparationLock(ctx, func() error {
		if s.stopping.Load() {
			return nil
		}
		paused, err := s.queue.Paused(ctx)
		if err != nil || s.stopping.Load() || paused {
			return err
		}
		control, err := s.queue.Control(ctx, *library)
		if err != nil || !control.Enabled {
			return err
		}
		job, err := s.queue.Job(ctx, *library)
		if err != nil {
			return err
		}
		if job.Exists && job.State != "completed" {
			return nil
		}
		counts, err := s.store.IphonePreparationCounts(ctx, *library)
		if err != nil {
			return err
		}
		if counts.Pending == 0 {
			return s.queue.SetControl(ctx, *library, false, control.Limit)
		}
		if job.Exists {
			if err = s.queue.Remove(ctx, *library); err != nil {
				return err
			}
		}
		return s.queue.Add(ctx, *library, control.Limit)
	})
}
