package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
)

// workerIphoneReferencePoll 合并同代巡检请求；结果属于该次promise，不能被下一轮覆盖。
type workerIphoneReferencePoll struct {
	done chan struct{}
	err  error
}

// WorkerIphoneReferences 迁移原match/index/refresh/cleanup协调器，借用完整安全事务和真实队列。
type WorkerIphoneReferences struct {
	*WorkerMetadataIphoneEvents
	store                                             ports.WorkerIphoneReferencesStore
	queue                                             ports.WorkerIphoneReferenceQueue
	files                                             ports.WorkerIphoneReferenceImageFiles
	reader                                            ports.WorkerIphoneReferenceImageReader
	references                                        ports.WorkerIphoneReferenceActions
	sources                                           ports.WorkerIphoneSourceRefresher
	metadata                                          ports.WorkerMetadataQueueJobs
	config                                            func() (*ports.WorkerIphoneReferenceConfig, error)
	enabled, microservices                            bool
	session                                           string
	stopping                                          atomic.Bool
	mutex                                             sync.Mutex
	polling                                           *workerIphoneReferencePoll
	matchAfter, sourceAfter, indexAfter, cleanupAfter string
	cancel                                            context.CancelFunc
	timerDone                                         chan struct{}
	closeOnce                                         sync.Once
	closeErr                                          error
}

// NewWorkerIphoneReferences 只装配依赖，enabled/microservices来自原显式角色开关，不自动扫描或读文件。
// events与queue共用同一实际引用生产端；config每次读取原备份投影，不创建额外缓存或ML客户端。
func NewWorkerIphoneReferences(store ports.WorkerIphoneReferencesStore, queue ports.WorkerIphoneReferenceQueue, files ports.WorkerIphoneReferenceImageFiles, reader ports.WorkerIphoneReferenceImageReader, references ports.WorkerIphoneReferenceActions, sources ports.WorkerIphoneSourceRefresher, metadata ports.WorkerMetadataQueueJobs, events *WorkerMetadataIphoneEvents, config func() (*ports.WorkerIphoneReferenceConfig, error), enabled, microservices bool, session string) (*WorkerIphoneReferences, error) {
	if store == nil || queue == nil || files == nil || reader == nil || references == nil || sources == nil || metadata == nil || events == nil || config == nil {
		return nil, errors.New("invalid reference coordinator dependencies")
	}
	return &WorkerIphoneReferences{WorkerMetadataIphoneEvents: events, store: store, queue: queue, files: files, reader: reader, references: references, sources: sources, metadata: metadata, config: config, enabled: enabled, microservices: microservices, session: session}, nil
}

// Start 按原开关和历史根启用；仅microservices消费并每30秒巡检，保留暂停/失败/完成记录。
// 初始化巡检失败向调用方传播；装配方必须同样关闭已创建的生命周期资源。
func (s *WorkerIphoneReferences) Start(ctx context.Context) error {
	cfg, err := s.config()
	if err != nil {
		return err
	}
	if !s.enabled || cfg == nil || cfg.HistoricalRoot == "" {
		return nil
	}
	if cfg.SnapshotRoot == "" || !filepath.IsAbs(cfg.SnapshotRoot) || filepath.Clean(cfg.SnapshotRoot) != cfg.SnapshotRoot {
		return errors.New("Explicit immutable backup snapshot root is required")
	}
	if s.session != "" && !workerIphoneReferenceUUID(s.session) {
		return errors.New("Invalid reference session ID")
	}
	if !s.microservices {
		return nil
	}
	s.mutex.Lock()
	if s.timerDone != nil {
		s.mutex.Unlock()
		return errors.New("reference coordinator already started")
	}
	s.mutex.Unlock()
	if err = s.queue.StartWorkerIphoneReferences(ctx, s.Process); err != nil {
		return err
	}
	timerCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.timerDone = make(chan struct{})
	go func() {
		defer close(s.timerDone)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-timerCtx.Done():
				return
			case <-ticker.C:
				if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
					slog.Error("Reference polling failed")
				}
			}
		}
	}()
	return s.Reconcile(ctx)
}

// workerIphoneReferenceUUID 保留原z.uuid可接受的规范UUID形态，包括显式nil/max值。
func workerIphoneReferenceUUID(value string) bool {
	return regexp.MustCompile(`(?i)^(?:[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`).MatchString(value)
}

// Reconcile 合并同代请求，只在源角色运行；停机不产生新巡检，不自动重试失败版本。
func (s *WorkerIphoneReferences) Reconcile(ctx context.Context) error {
	if !s.enabled || !s.microservices || s.stopping.Load() {
		return nil
	}
	s.mutex.Lock()
	// Close可能在锁外检查之后开始；持锁重核防止关闭方漏掉迟到的一轮巡检。
	if s.stopping.Load() {
		s.mutex.Unlock()
		return nil
	}
	if existing := s.polling; existing != nil {
		s.mutex.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-existing.done:
			return existing.err
		}
	}
	pending := &workerIphoneReferencePoll{done: make(chan struct{})}
	s.polling = pending
	s.mutex.Unlock()
	pending.err = s.poll(ctx)
	s.mutex.Lock()
	s.polling = nil
	close(pending.done)
	s.mutex.Unlock()
	return pending.err
}

// workerIphoneReferenceMatchJobs 给有限候选保留原generation与time/clip负载，不携带内容指纹。
func workerIphoneReferenceMatchJobs(rows []ports.WorkerMetadataReferenceCandidate, generation float64) []ports.WorkerIphoneReferenceJob {
	encoded := json.RawMessage("null")
	if !math.IsNaN(generation) && !math.IsInf(generation, 0) {
		encoded, _ = json.Marshal(generation)
	}
	out := make([]ports.WorkerIphoneReferenceJob, 0, len(rows))
	for _, row := range rows {
		embedding := row.HasEmbedding
		out = append(out, ports.WorkerIphoneReferenceJob{Action: "match", ID: row.ID, UpdateID: row.UpdateID, HasEmbedding: &embedding, Generation: encoded})
	}
	return out
}

// poll 按原match→refresh→index→cleanup顺序每种只安排100条，部分接收只推进已确认游标。
func (s *WorkerIphoneReferences) poll(ctx context.Context) error {
	cfg, err := s.config()
	if err != nil {
		return err
	}
	if cfg == nil {
		return nil
	}
	paused, err := s.queue.WorkerIphoneReferencePaused(ctx)
	if err != nil || paused {
		return err
	}
	pending, err := s.queue.WorkerIphoneReferencePending(ctx)
	if err != nil || pending >= 400 {
		return err
	}
	generation, err := s.queue.WorkerMetadataReferenceGeneration(ctx)
	if err != nil {
		return err
	}
	matches, err := s.store.WorkerIphoneReferenceMatchPage(ctx, cfg.LibraryID, cfg.HistoricalRoot+"/", cfg.Root+"/", s.matchAfter, 100)
	if err != nil {
		return err
	}
	accepted, err := s.queue.QueueWorkerIphoneReferences(ctx, workerIphoneReferenceMatchJobs(matches, generation))
	if err != nil {
		return err
	}
	if accepted < len(matches) {
		if accepted > 0 {
			s.matchAfter = matches[accepted-1].ID
		}
		return nil
	}
	s.matchAfter = ""
	if len(matches) > 0 {
		s.matchAfter = matches[len(matches)-1].ID
	}
	owner, err := s.store.WorkerIphoneReferenceLibraryOwner(ctx, cfg.LibraryID)
	if err != nil {
		return err
	}
	for _, indexing := range []bool{false, true} {
		pending, err = s.queue.WorkerIphoneReferencePending(ctx)
		if err != nil {
			return err
		}
		if pending >= 400 {
			continue
		}
		after := s.sourceAfter
		action := "refresh"
		if indexing {
			after = s.indexAfter
			action = "index"
		}
		rows, err := s.store.WorkerIphoneReferenceSourcePage(ctx, owner, cfg.LibraryID, strings.TrimSuffix(filepath.Clean(cfg.HistoricalRoot), "/")+"/", after, 100, indexing)
		if err != nil {
			return err
		}
		complete, err := s.enqueueSources(ctx, rows, action)
		if err != nil {
			return err
		}
		if !complete {
			return nil
		}
		next := ""
		if len(rows) > 0 {
			next = rows[len(rows)-1].ID
		}
		if indexing {
			s.indexAfter = next
		} else {
			s.sourceAfter = next
		}
	}
	if s.session == "" {
		return nil
	}
	ack, err := s.store.WorkerIphoneReferenceSessionAck(ctx, s.session)
	if err != nil {
		return err
	}
	if ack == nil {
		return nil
	}
	parts := strings.SplitN(*ack, "|", 3)
	if len(parts) < 2 || parts[0] != "AssetV2" || !workerIphoneReferenceUUID(parts[1]) {
		return nil
	}
	rows, err := s.store.WorkerIphoneReferenceCleanupPage(ctx, cfg.LibraryID, s.session, parts[1], cfg.HistoricalRoot+"/", cfg.Root+"/", s.cleanupAfter, 100)
	if err != nil {
		return err
	}
	items := make([]ports.WorkerIphoneReferenceJob, 0, len(rows))
	for _, row := range rows {
		items = append(items, ports.WorkerIphoneReferenceJob{Action: "cleanup", ID: row.ID, UpdateID: row.UpdateID})
	}
	accepted, err = s.queue.QueueWorkerIphoneReferences(ctx, items)
	if err != nil {
		return err
	}
	if accepted < len(rows) {
		if accepted > 0 {
			s.cleanupAfter = rows[accepted-1].ID
		}
		return nil
	}
	s.cleanupAfter = ""
	if len(rows) > 0 {
		s.cleanupAfter = rows[len(rows)-1].ID
	}
	return nil
}

// signature 对索引源执行原lstat/realpath普通文件校验；纳秒签名不进行浮点或毫秒转换。
func (s *WorkerIphoneReferences) signature(ctx context.Context, path string) (string, error) {
	stat, err := s.files.LstatWorkerIphoneReferenceImage(ctx, path)
	if err != nil {
		return "", err
	}
	if !stat.Regular {
		return "", errors.New("Unsafe image index source")
	}
	actual, err := s.files.RealpathWorkerIphoneReferenceImage(ctx, path)
	if err != nil {
		return "", err
	}
	if actual != path {
		return "", errors.New("Unsafe image index source")
	}
	return stat.Signature, nil
}

// enqueueSources 保留unavailable固定失败键，refresh仅在签名及完整内容缓存均相同时跳过。
func (s *WorkerIphoneReferences) enqueueSources(ctx context.Context, rows []ports.WorkerIphoneReferenceSourceCandidate, action string) (bool, error) {
	items := []ports.WorkerIphoneReferenceJob{}
	for _, row := range rows {
		signature, err := s.signature(ctx, row.OriginalPath)
		if err != nil {
			signature = "unavailable"
		}
		if action == "refresh" && row.CachedSignature != nil && signature == *row.CachedSignature && row.ContentChecksum != nil && row.CachedChecksum != nil && bytes.Equal(row.CachedChecksum, row.ContentChecksum) {
			continue
		}
		sum := sha256.Sum256([]byte(signature))
		items = append(items, ports.WorkerIphoneReferenceJob{Action: action, ID: row.ID, UpdateID: row.UpdateID, Signature: hex.EncodeToString(sum[:])})
	}
	accepted, err := s.queue.QueueWorkerIphoneReferences(ctx, items)
	return accepted == len(items), err
}

// refreshSource 复用完整恢复事务，提交后为尚无元数据的原手机版本补派原任务，并保留失败部分提交。
func (s *WorkerIphoneReferences) refreshSource(ctx context.Context, id string) (ports.WorkerIphoneSourceRefreshResult, error) {
	result, err := s.sources.RefreshWorkerIphoneReferenceSource(ctx, id)
	if err != nil {
		return result, err
	}
	if result.RecoveredAssetID != "" {
		kind, extracted, err := s.store.WorkerIphoneReferenceRecoveredMetadata(ctx, result.RecoveredAssetID)
		if err != nil {
			return result, err
		}
		if kind != "" && !extracted {
			payload, _ := json.Marshal(map[string]string{"id": result.RecoveredAssetID, "source": "upload", "assetType": kind})
			if err = s.store.QueueWorkerMetadataEventTask(ctx, result.RecoveredAssetID, "metadata-extraction"); err != nil {
				return result, err
			}
			if err = s.metadata.QueueWorkerMetadataExtraction(ctx, result.RecoveredAssetID, payload, kind); err != nil {
				_ = s.store.FailWorkerMetadataEventTask(ctx, result.RecoveredAssetID, "metadata-extraction", err)
				return result, err
			}
		}
	}
	return result, nil
}

// Process 校验持久版本后调用真实match/cleanup/index/refresh；任何异常只向队列暴露原固定错误码。
func (s *WorkerIphoneReferences) Process(ctx context.Context, job ports.WorkerIphoneReferenceJob) (ports.WorkerIphoneReferenceOutcome, error) {
	out, err := s.process(ctx, job)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, errors.New("REFERENCE_RECONCILIATION_FAILED")
	}
	return out, nil
}

// process 保留原已提交结果；skipped不是失败，unsafe评估不能被误当作可准备计划。
func (s *WorkerIphoneReferences) process(ctx context.Context, job ports.WorkerIphoneReferenceJob) (ports.WorkerIphoneReferenceOutcome, error) {
	cfg, err := s.config()
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	if cfg == nil {
		return ports.WorkerIphoneReferenceOutcome{Status: "skipped"}, nil
	}
	current, err := s.store.WorkerIphoneReferenceAsset(ctx, job.ID, cfg.LibraryID, false)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	if current == nil || current.LibraryID == nil || *current.LibraryID != cfg.LibraryID || current.UpdateID != job.UpdateID {
		return ports.WorkerIphoneReferenceOutcome{Status: "skipped"}, nil
	}
	if job.Action == "index" || job.Action == "refresh" {
		return s.indexSource(ctx, job, cfg)
	}
	if job.Action == "cleanup" {
		if s.session == "" {
			return ports.WorkerIphoneReferenceOutcome{}, errors.New("Cleanup session not configured")
		}
		status, err := s.references.Cleanup(ctx, job.ID, s.session)
		if err == nil {
			slog.Info("Reference cleanup", "assetId", job.ID, "status", status)
		}
		return ports.WorkerIphoneReferenceOutcome{Status: status}, err
	}
	assessment, err := s.references.AssessAsset(ctx, job.ID)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	if assessment == nil {
		return ports.WorkerIphoneReferenceOutcome{Status: "skipped"}, nil
	}
	if assessment.Status == "unsafe" {
		return ports.WorkerIphoneReferenceOutcome{}, errors.New("Unsafe reference assessment")
	}
	if assessment.Status != "matched" || assessment.Plan == nil {
		status := assessment.Status
		if status == "matched" {
			status = "skipped"
		}
		return ports.WorkerIphoneReferenceOutcome{Status: status}, nil
	}
	if _, err = s.references.Prepare(ctx, *assessment.Plan); err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	slog.Info("Reference prepared", "assetId", job.ID)
	return ports.WorkerIphoneReferenceOutcome{Status: "prepared"}, nil
}

// workerIphoneReferenceWithin 保留原目录边界，根自身不算子文件，拒绝字符串同前缀的相邻目录。
func workerIphoneReferenceWithin(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != "" && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}

// indexSource 先复核来源范围与签名，再读取实际图像；必要刷新恢复依赖后才发布严格索引和推进代次。
func (s *WorkerIphoneReferences) indexSource(ctx context.Context, job ports.WorkerIphoneReferenceJob, cfg *ports.WorkerIphoneReferenceConfig) (ports.WorkerIphoneReferenceOutcome, error) {
	source, err := s.store.WorkerIphoneReferenceAsset(ctx, job.ID, cfg.LibraryID, true)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	if source == nil {
		return ports.WorkerIphoneReferenceOutcome{}, errors.New("Image index source missing")
	}
	inside := false
	for _, path := range source.ImportPaths {
		actual, err := s.files.RealpathWorkerIphoneReferenceImage(ctx, path)
		if err != nil {
			return ports.WorkerIphoneReferenceOutcome{}, err
		}
		if workerIphoneReferenceWithin(actual, source.OriginalPath) {
			inside = true
		}
	}
	if workerIphoneReferenceWithin(cfg.HistoricalRoot, source.OriginalPath) || !inside {
		return ports.WorkerIphoneReferenceOutcome{}, errors.New("Image index source scope changed")
	}
	signature, err := s.signature(ctx, source.OriginalPath)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	sum := sha256.Sum256([]byte(signature))
	if hex.EncodeToString(sum[:]) != job.Signature {
		return ports.WorkerIphoneReferenceOutcome{Status: "skipped"}, nil
	}
	dependents, err := s.store.WorkerIphoneReferenceHasDependents(ctx, source.ID)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	origin, err := s.store.WorkerIphoneReferenceHasUpload(ctx, source.ID)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	if job.Action == "refresh" && !dependents && !origin {
		return ports.WorkerIphoneReferenceOutcome{Status: "skipped"}, nil
	}
	var image ports.WorkerIphoneReferenceImage
	if job.Action == "refresh" {
		fresh, err := s.refreshSource(ctx, source.ID)
		if err != nil {
			return ports.WorkerIphoneReferenceOutcome{}, err
		}
		image = ports.WorkerIphoneReferenceImage{Checksum: fresh.Checksum, Signature: fresh.Signature, Image: fresh.ImageFingerprint}
	} else {
		image, err = s.reader.ReadWorkerIphoneReferenceImage(ctx, source.OriginalPath)
		if err != nil {
			var unsupported *ports.WorkerIphoneReferenceUnsupportedImage
			if errors.As(err, &unsupported) {
				return ports.WorkerIphoneReferenceOutcome{Status: "unsupported"}, nil
			}
			return ports.WorkerIphoneReferenceOutcome{}, err
		}
	}
	checksum, err := hex.DecodeString(image.Checksum)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	if !bytes.Equal(source.ContentChecksum, checksum) && job.Action != "refresh" {
		if dependents || origin {
			if _, err = s.refreshSource(ctx, source.ID); err != nil {
				return ports.WorkerIphoneReferenceOutcome{}, err
			}
		} else {
			if err = s.store.UpdateWorkerIphoneReferenceContent(ctx, *source, checksum, func() (string, error) { return s.signature(ctx, source.OriginalPath) }, image.Signature); err != nil {
				return ports.WorkerIphoneReferenceOutcome{}, err
			}
		}
	}
	current, err := s.store.WorkerIphoneReferenceAsset(ctx, source.ID, cfg.LibraryID, false)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	if current == nil {
		return ports.WorkerIphoneReferenceOutcome{}, errors.New("Image index source missing")
	}
	header, err := s.files.ReadWorkerIphoneReferenceHeader(ctx, source.OriginalPath)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	signature, err = s.signature(ctx, source.OriginalPath)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	if signature != image.Signature {
		return ports.WorkerIphoneReferenceOutcome{}, errors.New("Image index source changed")
	}
	cached, err := s.store.WorkerIphoneReferenceFingerprint(ctx, source.ID)
	if err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	format := "JPEG"
	if bytes.Equal(header, []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		format = "PNG"
	} else if len(header) >= 8 && string(header[4:8]) == "ftyp" {
		format = "HEIC"
	}
	if err = s.store.PublishWorkerIphoneReferenceFingerprint(ctx, ports.WorkerIphoneReferenceIndexPublication{AssetID: source.ID, OriginalPath: current.OriginalPath, UpdateID: current.UpdateID, FileChecksum: checksum, ImageFingerprint: image.Image, Signature: image.Signature, Format: format}); err != nil {
		return ports.WorkerIphoneReferenceOutcome{}, err
	}
	if cached == nil || !bytes.Equal(cached.FileChecksum, checksum) || cached.ImageFingerprint != image.Image {
		if err = s.queue.AdvanceWorkerIphoneReferenceGeneration(ctx); err != nil {
			return ports.WorkerIphoneReferenceOutcome{}, err
		}
	}
	status := "indexed"
	if job.Action == "refresh" {
		status = "refreshed"
	}
	return ports.WorkerIphoneReferenceOutcome{Status: status}, nil
}

// Close 停止新事件与定时生产，等待在途巡检和有限消费者结束，不删除或自动恢复旧作业。
func (s *WorkerIphoneReferences) Close() error {
	s.closeOnce.Do(func() {
		s.stopping.Store(true)
		s.WorkerMetadataIphoneEvents.Close()
		if s.cancel != nil {
			s.cancel()
		}
		if s.timerDone != nil {
			<-s.timerDone
		}
		s.mutex.Lock()
		polling := s.polling
		s.mutex.Unlock()
		if polling != nil {
			<-polling.done
			if polling.err != nil {
				slog.Error("Reference polling failed during shutdown")
			}
		}
		s.closeErr = s.queue.Close()
	})
	return s.closeErr
}
