package application

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// WorkerIphoneReferenceService 保留原评估/851发布/手机确认清理/恢复事务；不接收客户端路径作为资产授权。
type WorkerIphoneReferenceService struct {
	store  ports.WorkerIphoneReferenceServiceStore
	files  ports.WorkerIphoneReferenceServiceFiles
	reader ports.WorkerIphoneReferenceImageReader
	config func() (*ports.WorkerIphoneReferenceConfig, error)
}

// NewWorkerIphoneReferenceService 借用真实数据库、文件及严格reader；构造不读原片、不持锁、不启动队列。
func NewWorkerIphoneReferenceService(store ports.WorkerIphoneReferenceServiceStore, files ports.WorkerIphoneReferenceServiceFiles, reader ports.WorkerIphoneReferenceImageReader, config func() (*ports.WorkerIphoneReferenceConfig, error)) (*WorkerIphoneReferenceService, error) {
	if store == nil || files == nil || reader == nil || config == nil {
		return nil, errors.New("reference service dependencies required")
	}
	return &WorkerIphoneReferenceService{store, files, reader, config}, nil
}

// workerReferenceImageName 保留原JPEG/PNG/HEIC/HEIF扩展名候选范围，最终格式仍由真实reader验证。
var workerReferenceImageName = regexp.MustCompile(`(?i)\.(?:jpe?g|png|heic|heif)$`)

// workerReferenceAckID 沿用原36位小写hex/连字符规则，不机械收紧已保存的手机确认协议。
var workerReferenceAckID = regexp.MustCompile(`^[a-f\d-]{36}$`)

// referenceWithin 使用原路径分隔符边界，不用字符串前缀把邻近目录纳入上传或清理范围。
func referenceWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// referenceString 解引用可空路径，保持原JS空字符串与未设置均不构成授权。
func referenceString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// referenceChecksum 保留NULL与空bytea的调用侧分支，编码本身只产生原小写完整摘要。
func referenceChecksum(value []byte) string { return hex.EncodeToString(value) }

// referenceScope 每次重新读取实际库与canonical根；任一导入根缺失都拒绝本轮，不能猜测其他用户或库。
func (s *WorkerIphoneReferenceService) referenceScope(ctx context.Context) (ports.WorkerIphoneReferenceScope, ports.WorkerIphoneReferenceConfig, error) {
	var scope ports.WorkerIphoneReferenceScope
	config, err := s.config()
	if err != nil {
		return scope, ports.WorkerIphoneReferenceConfig{}, err
	}
	if config == nil || config.HistoricalRoot == "" {
		return scope, ports.WorkerIphoneReferenceConfig{}, errors.New("Historical backup staging must be configured")
	}
	library, err := s.store.ReferenceLibrary(ctx, config.LibraryID)
	if err != nil {
		return scope, *config, err
	}
	if library == nil {
		return scope, *config, errors.New("no result")
	}
	if library.DeletedAt != nil {
		return scope, *config, errors.New("Backup library is deleted")
	}
	historical, err := s.files.RealWorkerIphoneReferencePath(ctx, config.HistoricalRoot)
	if err != nil {
		return scope, *config, err
	}
	root, err := s.files.RealWorkerIphoneReferencePath(ctx, config.Root)
	if err != nil {
		return scope, *config, err
	}
	imports := make([]string, 0, len(library.ImportPaths))
	inside := false
	for _, path := range library.ImportPaths {
		actual, e := s.files.RealWorkerIphoneReferencePath(ctx, path)
		if e != nil {
			return scope, *config, e
		}
		imports = append(imports, actual)
		inside = inside || referenceWithin(actual, historical)
	}
	if referenceWithin(root, historical) || referenceWithin(historical, root) || !inside {
		return scope, *config, errors.New("Invalid historical backup root")
	}
	return ports.WorkerIphoneReferenceScope{LibraryID: library.ID, OwnerID: library.OwnerID, Root: root, HistoricalRoot: historical, Imports: imports}, *config, nil
}

// referenceUploadPath 历史暂存路径由scope授权，常规根必须有精确可信upload_origin路径与完整checksum证明。
func (s *WorkerIphoneReferenceService) referenceUploadPath(ctx context.Context, q ports.WorkerIphoneReferenceReadQueries, version ports.WorkerIphoneReferenceServiceAsset, path string, checksum []byte, scope ports.WorkerIphoneReferenceScope) (bool, error) {
	if referenceWithin(scope.HistoricalRoot, path) {
		return true, nil
	}
	if !referenceWithin(scope.Root, path) {
		return false, nil
	}
	origin, err := q.ReferenceUpload(ctx, version.ID)
	return err == nil && origin != nil && origin.OriginalPath == path && bytes.Equal(origin.Checksum, checksum), err
}

// referenceOwnedAvailable 保留原两行归属/可用性检查；不以当前外部路径替换逻辑用户身份。
func referenceOwnedAvailable(version, source *ports.WorkerIphoneReferenceServiceAsset, scope ports.WorkerIphoneReferenceScope) bool {
	return version != nil && source != nil && version.ID != source.ID && version.OwnerID == scope.OwnerID && source.OwnerID == scope.OwnerID && referenceString(version.LibraryID) == scope.LibraryID && referenceString(source.LibraryID) == scope.LibraryID && !version.IsOffline && !source.IsOffline && version.DeletedAt == nil && source.DeletedAt == nil
}

// referenceUnsupported 仅把明确未支持图像归类unsupported；I/O和真实校验失败不得跳过清理。
func referenceUnsupported(err error) bool {
	var unsupported *ports.WorkerIphoneReferenceUnsupportedImage
	return errors.As(err, &unsupported)
}

// Assess 执行原1..2000有界只读评估，after为服务器分页下界；不创建引用或删除文件。
func (s *WorkerIphoneReferenceService) Assess(ctx context.Context, limit int, after string) ([]ports.WorkerIphoneReferenceAssessment, error) {
	return s.referenceAssessVersions(ctx, limit, after, "")
}

// AssessAsset 复用完整评估路径，缺少当前范围候选返回nil，不能将未匹配当成已完成发布。
func (s *WorkerIphoneReferenceService) AssessAsset(ctx context.Context, id string) (*ports.WorkerIphoneReferenceAssessment, error) {
	rows, err := s.referenceAssessVersions(ctx, 1, "", id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// referenceAssessVersions 按原ID顺序逐项评估；任一候选读取异常使当前版本unsafe，继续下一逻辑版本。
func (s *WorkerIphoneReferenceService) referenceAssessVersions(ctx context.Context, limit int, after, id string) ([]ports.WorkerIphoneReferenceAssessment, error) {
	if limit < 1 || limit > 2000 {
		return nil, errors.New("Reference batch limit must be between 1 and 2000")
	}
	scope, _, err := s.referenceScope(ctx)
	if err != nil {
		return nil, err
	}
	versions, err := s.store.ReferenceVersions(ctx, scope, limit, after, id)
	if err != nil {
		return nil, err
	}
	results := make([]ports.WorkerIphoneReferenceAssessment, 0, len(versions))
	for _, version := range versions {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		assessment, e := s.referenceAssessOne(ctx, scope, version)
		if e != nil {
			assessment = ports.WorkerIphoneReferenceAssessment{ID: version.ID, Status: "unsafe", Reason: e.Error()}
			if referenceUnsupported(e) {
				assessment.Status = "unsupported"
			}
		}
		results = append(results, assessment)
	}
	return results, nil
}

// referenceAssessOne 按真实编码索引→±2秒64候选→只读CLIP12候选懒查找，命中后不再执行后续查询。
func (s *WorkerIphoneReferenceService) referenceAssessOne(ctx context.Context, scope ports.WorkerIphoneReferenceScope, version ports.WorkerIphoneReferenceServiceAsset) (ports.WorkerIphoneReferenceAssessment, error) {
	result := ports.WorkerIphoneReferenceAssessment{ID: version.ID, Status: "unmatched"}
	if !workerReferenceImageName.MatchString(version.OriginalPath) || version.ContentChecksum == nil {
		result.Status = "unsupported"
		return result, nil
	}
	actual, err := s.files.RealWorkerIphoneReferencePath(ctx, version.OriginalPath)
	if err != nil {
		return result, err
	}
	upload, err := s.referenceUploadPath(ctx, s.store, version, actual, version.ContentChecksum, scope)
	if err != nil {
		return result, err
	}
	if !upload {
		return result, errors.New("Staged file escapes configured root")
	}
	fresh, err := s.reader.ReadWorkerIphoneReferenceImage(ctx, version.OriginalPath)
	if err != nil {
		return result, err
	}
	if fresh.Checksum != referenceChecksum(version.ContentChecksum) {
		return result, errors.New("Staged checksum changed")
	}
	seen := map[string]bool{}
	conflict := false
	// candidates 只处理尚未检验的真实源，完整字节及编码相等之后才检查stack/Sidecar冲突。
	candidates := func(rows []ports.WorkerIphoneReferenceServiceAsset, indexed bool) (bool, error) {
		for _, source := range rows {
			if indexed && referenceWithin(scope.HistoricalRoot, source.OriginalPath) {
				continue
			}
			if seen[source.ID] {
				continue
			}
			seen[source.ID] = true
			if referenceWithin(scope.HistoricalRoot, source.OriginalPath) || !workerReferenceImageName.MatchString(source.OriginalPath) {
				continue
			}
			inside := false
			for _, root := range scope.Imports {
				inside = inside || referenceWithin(root, source.OriginalPath)
			}
			if !inside {
				continue
			}
			existing, e := s.reader.ReadWorkerIphoneReferenceImage(ctx, source.OriginalPath)
			if e != nil {
				if referenceUnsupported(e) {
					continue
				}
				return false, e
			}
			if existing.Checksum != referenceChecksum(source.ContentChecksum) || existing.Image != fresh.Image {
				continue
			}
			if referenceString(version.StackID) != "" && referenceString(version.StackID) != referenceString(source.StackID) {
				conflict = true
				continue
			}
			sidecar, e := s.store.ReferenceHasSidecar(ctx, []string{version.ID, source.ID})
			if e != nil {
				return false, e
			}
			if sidecar {
				conflict = true
				continue
			}
			result.Status = "matched"
			result.Plan = &ports.WorkerIphoneReferencePlan{VersionID: version.ID, SourceID: source.ID, StagedPath: version.OriginalPath, SourcePath: source.OriginalPath, VersionChecksum: fresh.Checksum, SourceChecksum: existing.Checksum, Image: fresh.Image, Metadata: fresh.Metadata}
			return true, nil
		}
		return false, nil
	}
	if fresh.Image != "" {
		rows, e := s.store.ReferenceImageCandidates(ctx, scope, fresh.Image, version.ID)
		if e != nil {
			return result, e
		}
		found, e := candidates(rows, true)
		if e != nil || found {
			return result, e
		}
	}
	nearby, err := s.store.ReferenceNearbyCandidates(ctx, scope, version)
	if err != nil {
		return result, err
	}
	found, err := candidates(nearby, false)
	if err != nil || found {
		return result, err
	}
	visual, err := s.store.ReferenceVisualCandidates(ctx, scope, version)
	if err != nil {
		return result, err
	}
	found, err = candidates(visual, false)
	if err != nil || found {
		return result, err
	}
	if conflict {
		result.Status = "conflict"
	}
	return result, nil
}

// referenceValidateState 在当前连接复核独立源及关联数据，不能用锁外reader证据代替事务状态。
func (s *WorkerIphoneReferenceService) referenceValidateState(ctx context.Context, q ports.WorkerIphoneReferenceReadQueries, plan ports.WorkerIphoneReferencePlan, version, source ports.WorkerIphoneReferenceServiceAsset) error {
	if source.BackupChecksum != nil || source.IsOffline || source.DeletedAt != nil || source.OwnerID != version.OwnerID || referenceString(source.LibraryID) != referenceString(version.LibraryID) || source.OriginalPath != plan.SourcePath || source.ContentChecksum == nil || referenceChecksum(source.ContentChecksum) != plan.SourceChecksum {
		return errors.New("Backup source changed")
	}
	sidecar, err := q.ReferenceHasSidecar(ctx, []string{version.ID, source.ID})
	if err != nil {
		return err
	}
	if sidecar {
		return errors.New("Backup reference has unsupported associated data")
	}
	return nil
}

// referencePrepareEvidence 在851锁外读取严格图像/元数据证据，已经关联时不读取可能已合法删除的stage。
func (s *WorkerIphoneReferenceService) referencePrepareEvidence(ctx context.Context, scope ports.WorkerIphoneReferenceScope, plan ports.WorkerIphoneReferencePlan) (*[2]ports.WorkerIphoneReferenceImage, error) {
	version, err := s.store.ReferenceAsset(ctx, plan.VersionID)
	if err != nil {
		return nil, err
	}
	source, err := s.store.ReferenceAsset(ctx, plan.SourceID)
	if err != nil {
		return nil, err
	}
	if !referenceOwnedAvailable(version, source, scope) {
		return nil, errors.New("Backup reference ownership or availability changed")
	}
	if version.BackupChecksum != nil {
		return nil, nil
	}
	upload, err := s.referenceUploadPath(ctx, s.store, *version, plan.StagedPath, decodeReferenceChecksum(plan.VersionChecksum), scope)
	if err != nil {
		return nil, err
	}
	if source.BackupChecksum != nil || source.OriginalPath != plan.SourcePath || version.OriginalPath != plan.StagedPath || !upload || referenceWithin(scope.HistoricalRoot, plan.SourcePath) {
		return nil, errors.New("Backup reference paths changed")
	}
	if err = s.referenceValidateState(ctx, s.store, plan, *version, *source); err != nil {
		return nil, err
	}
	fresh, err := s.reader.ReadWorkerIphoneReferenceImage(ctx, plan.StagedPath)
	if err != nil {
		return nil, err
	}
	existing, err := s.reader.ReadWorkerIphoneReferenceImage(ctx, plan.SourcePath)
	if err != nil {
		return nil, err
	}
	if fresh.Checksum != plan.VersionChecksum || existing.Checksum != plan.SourceChecksum || fresh.Image != existing.Image || (plan.Image != "" && fresh.Image != plan.Image) || (plan.Metadata != "" && fresh.Metadata != plan.Metadata) {
		return nil, errors.New("Backup files are not metadata-only equivalents")
	}
	return &[2]ports.WorkerIphoneReferenceImage{fresh, existing}, nil
}

// decodeReferenceChecksum 沿原Buffer.from(hex)供服务器计划解码；无效摘要不会取得实际文件证据或授权清理。
func decodeReferenceChecksum(value string) []byte {
	decoded, _ := hex.DecodeString(value)
	return decoded
}

// Prepare 锁外证据完成后在原851事务内先锁B后锁A，固定独立pin再切换引用，保留客户端匹配身份。
func (s *WorkerIphoneReferenceService) Prepare(ctx context.Context, plan ports.WorkerIphoneReferencePlan) (ports.WorkerIphoneReferenceIdentity, error) {
	scope, config, err := s.referenceScope(ctx)
	if err != nil {
		return ports.WorkerIphoneReferenceIdentity{}, err
	}
	evidence, err := s.referencePrepareEvidence(ctx, scope, plan)
	if err != nil {
		return ports.WorkerIphoneReferenceIdentity{}, err
	}
	var identity ports.WorkerIphoneReferenceIdentity
	err = s.store.WithWorkerIphoneReferenceTransaction(ctx, func(tx ports.WorkerIphoneReferenceServiceTx) error {
		source, e := tx.LockReferenceAsset(ctx, plan.SourceID)
		if e != nil {
			return e
		}
		version, e := tx.LockReferenceAsset(ctx, plan.VersionID)
		if e != nil {
			return e
		}
		if !referenceOwnedAvailable(version, source, scope) {
			return errors.New("Backup reference ownership or availability changed")
		}
		if version.BackupChecksum != nil {
			if referenceString(version.BackupSourceID) != source.ID || referenceChecksum(version.BackupChecksum) != plan.VersionChecksum || version.ContentChecksum == nil || referenceChecksum(version.ContentChecksum) != plan.SourceChecksum {
				return errors.New("Conflicting backup reference")
			}
			identity = ports.WorkerIphoneReferenceIdentity{ID: version.ID, UpdateID: version.UpdateID}
			return nil
		}
		upload, e := s.referenceUploadPath(ctx, tx, *version, plan.StagedPath, decodeReferenceChecksum(plan.VersionChecksum), scope)
		if e != nil {
			return e
		}
		if source.BackupChecksum != nil || source.OriginalPath != plan.SourcePath || version.OriginalPath != plan.StagedPath || !upload || referenceWithin(scope.HistoricalRoot, plan.SourcePath) {
			return errors.New("Backup reference paths changed")
		}
		if e = s.referenceValidateState(ctx, tx, plan, *version, *source); e != nil {
			return e
		}
		if evidence == nil {
			return errors.New("Backup evidence became stale before reference commit")
		}
		phone, e := s.files.ReadPreparedWorkerIphoneReference(ctx, plan.StagedPath, evidence[0].Signature, evidence[0].Checksum)
		if e != nil {
			return e
		}
		sourceBytes, e := s.files.ReadPreparedWorkerIphoneReference(ctx, plan.SourcePath, evidence[1].Signature, evidence[1].Checksum)
		if e != nil {
			return e
		}
		recovery, e := domain.CreateWorkerIphoneReferenceRecovery(phone, sourceBytes)
		if e != nil {
			return e
		}
		restored, e := domain.RestoreBackupImage(sourceBytes, recovery)
		if e != nil {
			return e
		}
		if !bytes.Equal(restored, phone) {
			return errors.New("Backup recovery verification failed")
		}
		if config.SnapshotRoot == "" {
			return errors.New("Immutable backup snapshot root is required")
		}
		snapshot, e := s.files.CreateWorkerIphoneReferenceSnapshot(ctx, config.SnapshotRoot, source.OriginalPath, source.ID, plan.SourceChecksum)
		if e != nil {
			return e
		}
		if e = tx.RecordReferenceSnapshot(ctx, ports.WorkerIphoneReferenceSnapshotInput{SourceID: source.ID, OwnerID: scope.OwnerID, LibraryID: scope.LibraryID, SourcePath: source.OriginalPath, Checksum: decodeReferenceChecksum(plan.SourceChecksum), Path: snapshot.Path, Signature: snapshot.Signature}); e != nil {
			return e
		}
		if referenceString(version.StackID) != "" && referenceString(version.StackID) != referenceString(source.StackID) {
			return errors.New("Backup reference stack conflict")
		}
		stack := referenceString(source.StackID)
		if stack == "" {
			stack, e = tx.CreateReferenceStack(ctx, scope.OwnerID, source.ID)
			if e != nil {
				return e
			}
			if e = tx.AssignReferenceStack(ctx, source.ID, stack); e != nil {
				return e
			}
		}
		var clientChecksum []byte
		identity, clientChecksum, e = tx.PublishReference(ctx, ports.WorkerIphoneReferencePublication{VersionID: version.ID, SourceID: source.ID, SourcePath: source.OriginalPath, StagedPath: plan.StagedPath, StackID: stack, VersionChecksum: decodeReferenceChecksum(plan.VersionChecksum), SourceChecksum: decodeReferenceChecksum(plan.SourceChecksum), Metadata: recovery})
		if e != nil {
			return e
		}
		if version.ClientChecksum != nil && (clientChecksum == nil || !bytes.Equal(version.ClientChecksum, clientChecksum)) {
			return errors.New("Backup matching identity changed")
		}
		return nil
	})
	if err != nil {
		return ports.WorkerIphoneReferenceIdentity{}, err
	}
	return identity, nil
}

// referenceAssertSnapshotIdentity 将pin路径严格绑定root/sourceId/checksum，不能让另一个资产的合法pin冒充当前来源。
func referenceAssertSnapshotIdentity(path, root, id string, checksum []byte) error {
	digest := referenceChecksum(checksum)
	for _, suffix := range []string{"jpg", "png", "heic"} {
		if path == filepath.Join(root, id, digest+"."+suffix) {
			return nil
		}
	}
	return errors.New("Backup snapshot path does not match its identity")
}

// referenceSignatureEqual 保留真正缺失(nil)与稳定签名两种状态，不能用空字符串掩盖路径错误。
func referenceSignatureEqual(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// referenceRedundantSnapshot 只回收当前可信上传的精确自有pin，任何其它快照/离线资产使用者都使本轮拒绝删除。
func (s *WorkerIphoneReferenceService) referenceRedundantSnapshot(ctx context.Context, tx ports.WorkerIphoneReferenceServiceTx, version, source ports.WorkerIphoneReferenceServiceAsset, pinned, root string) (*ports.WorkerIphoneReferenceSnapshotRecord, *string, error) {
	origin, err := tx.ReferenceUpload(ctx, version.ID)
	if err != nil {
		return nil, nil, err
	}
	if !version.IsExternal || !source.IsExternal || version.BackupChecksum == nil || origin == nil || origin.OriginalPath != referenceString(version.BackupOriginalPath) || !bytes.Equal(origin.Checksum, version.BackupChecksum) {
		return nil, nil, nil
	}
	own, err := tx.ReferenceSnapshot(ctx, version.ID, version.BackupChecksum)
	if err != nil || own == nil {
		return nil, nil, err
	}
	if err = referenceAssertSnapshotIdentity(own.Path, root, version.ID, version.BackupChecksum); err != nil {
		return nil, nil, err
	}
	used, err := tx.ReferenceSnapshotConsumers(ctx, *own)
	if err != nil {
		return nil, nil, err
	}
	if own.Path == pinned || used {
		return nil, nil, errors.New("Redundant upload snapshot is still referenced")
	}
	signature, err := s.files.WorkerIphoneReferenceSignatureOrAbsent(ctx, own.Path)
	if err != nil {
		return nil, nil, err
	}
	if signature != nil {
		if _, err = s.files.ReadWorkerIphoneReferenceSnapshot(ctx, root, own.Path, referenceChecksum(own.Checksum)); err != nil {
			return nil, nil, err
		}
		current, e := s.files.WorkerIphoneReferenceSignature(ctx, own.Path)
		if e != nil {
			return nil, nil, e
		}
		if *signature != own.Signature || *signature != current {
			return nil, nil, errors.New("Redundant upload snapshot changed before cleanup")
		}
	}
	return own, signature, nil
}

// Cleanup 必须重新取得同用户手机双checkpoint确认和pin→上传版本完整恢复证明，然后才移除精确stage/冗余自有pin。
func (s *WorkerIphoneReferenceService) Cleanup(ctx context.Context, id, sessionID string) (string, error) {
	scope, config, err := s.referenceScope(ctx)
	if err != nil {
		return "", err
	}
	outcome := ""
	err = s.store.WithWorkerIphoneReferenceTransaction(ctx, func(tx ports.WorkerIphoneReferenceServiceTx) error {
		initial, e := tx.ReferenceAsset(ctx, id)
		if e != nil {
			return e
		}
		if initial == nil {
			return errors.New("no result")
		}
		if referenceString(initial.BackupSourceID) == "" {
			return errors.New("Missing backup source")
		}
		source, e := tx.LockReferenceAsset(ctx, *initial.BackupSourceID)
		if e != nil {
			return e
		}
		if source == nil {
			return errors.New("no result")
		}
		version, e := tx.LockReferenceAsset(ctx, id)
		if e != nil {
			return e
		}
		if version == nil {
			return errors.New("no result")
		}
		session, e := tx.ReferenceSession(ctx, sessionID)
		if e != nil {
			return e
		}
		if session == nil {
			return errors.New("no result")
		}
		if version.OwnerID != scope.OwnerID || referenceString(version.LibraryID) != scope.LibraryID || session.UserID != scope.OwnerID || session.IsPendingSyncReset || version.BackupChecksum == nil || referenceString(version.BackupSourceID) != source.ID || referenceString(version.BackupOriginalPath) == "" || version.ContentChecksum == nil || version.BackupMetadata == nil || version.IsOffline || version.DeletedAt != nil {
			return errors.New("Backup reference is not ready for cleanup")
		}
		checkpoints, e := tx.ReferenceCheckpoints(ctx, sessionID, version.UpdatedAt.Truncate(time.Millisecond))
		if e != nil {
			return e
		}
		assetAck := ""
		complete := false
		for _, checkpoint := range checkpoints {
			if checkpoint.Type == "AssetV2" && assetAck == "" {
				assetAck = checkpoint.Ack
			}
			complete = complete || checkpoint.Type == "SyncCompleteV1"
		}
		ack := strings.SplitN(assetAck, "|", 3)
		if len(ack) < 2 || !complete || ack[0] != "AssetV2" || !workerReferenceAckID.MatchString(ack[1]) || ack[1] < version.UpdateID {
			return errors.New("Phone must acknowledge the backup reference before cleanup")
		}
		stage := *version.BackupOriginalPath
		upload, e := s.referenceUploadPath(ctx, tx, *version, stage, version.BackupChecksum, scope)
		if e != nil {
			return e
		}
		if !upload || referenceWithin(scope.HistoricalRoot, version.OriginalPath) {
			return errors.New("Unsafe backup cleanup path")
		}
		if source.OwnerID != scope.OwnerID || referenceString(source.LibraryID) != scope.LibraryID || source.BackupChecksum != nil || referenceString(source.BackupSourceID) != "" || source.ID == version.ID || source.DeletedAt != nil || source.IsOffline {
			return errors.New("Backup source ownership or availability changed")
		}
		stageSignature, e := s.files.WorkerIphoneReferenceSignatureOrAbsent(ctx, stage)
		if e != nil {
			return e
		}
		snapshot, e := tx.ReferenceSnapshot(ctx, source.ID, version.ContentChecksum)
		if e != nil {
			return e
		}
		if snapshot == nil || config.SnapshotRoot == "" {
			return errors.New("Verified immutable backup snapshot is required")
		}
		if e = referenceAssertSnapshotIdentity(snapshot.Path, config.SnapshotRoot, source.ID, version.ContentChecksum); e != nil {
			return e
		}
		pinned, e := s.files.ReadWorkerIphoneReferenceSnapshot(ctx, config.SnapshotRoot, snapshot.Path, referenceChecksum(version.ContentChecksum))
		if e != nil {
			return e
		}
		restored, e := domain.RestoreBackupImage(pinned, version.BackupMetadata)
		if e != nil {
			return e
		}
		sum := sha1.Sum(restored)
		if hex.EncodeToString(sum[:]) != referenceChecksum(version.BackupChecksum) {
			return errors.New("Backup recovery checksum mismatch")
		}
		if stageSignature != nil {
			staged, e := s.files.ReadPreparedWorkerIphoneReference(ctx, stage, *stageSignature, referenceChecksum(version.BackupChecksum))
			if e != nil {
				return e
			}
			if !bytes.Equal(restored, staged) {
				return errors.New("Staged original changed before cleanup")
			}
		}
		used, e := tx.ReferencePathUsed(ctx, stage)
		if e != nil {
			return e
		}
		if used {
			return errors.New("Staged file is still referenced by an asset")
		}
		redundant, ownSignature, e := s.referenceRedundantSnapshot(ctx, tx, *version, *source, snapshot.Path, config.SnapshotRoot)
		if e != nil {
			return e
		}
		currentStage, e := s.files.WorkerIphoneReferenceSignatureOrAbsent(ctx, stage)
		if e != nil {
			return e
		}
		if !referenceSignatureEqual(stageSignature, currentStage) {
			return errors.New("Staged original changed before cleanup")
		}
		if stageSignature != nil {
			if e = s.files.UnlinkWorkerIphoneReference(ctx, stage); e != nil {
				return e
			}
			if e = s.files.SyncWorkerIphoneReferenceDirectory(ctx, filepath.Dir(stage)); e != nil {
				return e
			}
		}
		if redundant != nil {
			current, e := s.files.WorkerIphoneReferenceSignatureOrAbsent(ctx, redundant.Path)
			if e != nil {
				return e
			}
			if !referenceSignatureEqual(current, ownSignature) {
				return errors.New("Redundant upload snapshot changed before cleanup")
			}
			if current != nil {
				if e = s.files.UnlinkWorkerIphoneReference(ctx, redundant.Path); e != nil {
					return e
				}
				if e = s.files.SyncWorkerIphoneReferenceDirectory(ctx, filepath.Dir(redundant.Path)); e != nil {
					return e
				}
			}
			if e = tx.DeleteReferenceRedundantSnapshot(ctx, version.ID, *redundant); e != nil {
				return e
			}
		}
		outcome = "absent"
		if stageSignature != nil {
			outcome = "cleaned"
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return outcome, nil
}

// Restore 先从不可变pin（旧记录可回退NAS源）无损恢复stage并固定A自有pin，再撤销数据库引用；不覆盖NAS原片。
func (s *WorkerIphoneReferenceService) Restore(ctx context.Context, id string) (string, error) {
	scope, config, err := s.referenceScope(ctx)
	if err != nil {
		return "", err
	}
	outcome := ""
	err = s.store.WithWorkerIphoneReferenceTransaction(ctx, func(tx ports.WorkerIphoneReferenceServiceTx) error {
		initial, e := tx.ReferenceAsset(ctx, id)
		if e != nil {
			return e
		}
		if initial == nil {
			return errors.New("no result")
		}
		var source *ports.WorkerIphoneReferenceServiceAsset
		if referenceString(initial.BackupSourceID) != "" {
			source, e = tx.LockReferenceAsset(ctx, *initial.BackupSourceID)
			if e != nil {
				return e
			}
		}
		version, e := tx.LockReferenceAsset(ctx, id)
		if e != nil {
			return e
		}
		if version == nil {
			return errors.New("no result")
		}
		if version.OwnerID != scope.OwnerID || referenceString(version.LibraryID) != scope.LibraryID {
			return errors.New("Invalid backup restore owner")
		}
		if version.BackupChecksum == nil {
			outcome = "not-referenced"
			return nil
		}
		upload, e := s.referenceUploadPath(ctx, tx, *version, referenceString(version.BackupOriginalPath), version.BackupChecksum, scope)
		if e != nil {
			return e
		}
		if referenceString(version.BackupSourceID) == "" || version.BackupMetadata == nil || referenceString(version.BackupOriginalPath) == "" || !upload || referenceWithin(scope.HistoricalRoot, version.OriginalPath) {
			return errors.New("Unsafe backup restore path")
		}
		if source == nil || source.ID != referenceString(version.BackupSourceID) || source.ID == version.ID || source.OwnerID != scope.OwnerID || referenceString(source.LibraryID) != scope.LibraryID {
			return errors.New("Backup restore source is unavailable")
		}
		var snapshot *ports.WorkerIphoneReferenceSnapshotRecord
		if version.ContentChecksum != nil {
			snapshot, e = tx.ReferenceSnapshot(ctx, source.ID, version.ContentChecksum)
			if e != nil {
				return e
			}
		}
		if config.SnapshotRoot == "" {
			return errors.New("Immutable backup snapshot root is required")
		}
		var sourceBytes []byte
		if snapshot != nil && version.ContentChecksum != nil {
			if e = referenceAssertSnapshotIdentity(snapshot.Path, config.SnapshotRoot, source.ID, version.ContentChecksum); e != nil {
				return e
			}
			sourceBytes, e = s.files.ReadWorkerIphoneReferenceSnapshot(ctx, config.SnapshotRoot, snapshot.Path, referenceChecksum(version.ContentChecksum))
		} else {
			sourceBytes, e = s.files.ReadWorkerIphoneReferenceFallback(ctx, version.OriginalPath)
		}
		if e != nil {
			return e
		}
		phone, e := domain.RestoreBackupImage(sourceBytes, version.BackupMetadata)
		if e != nil {
			return e
		}
		sum := sha1.Sum(phone)
		if hex.EncodeToString(sum[:]) != referenceChecksum(version.BackupChecksum) {
			return errors.New("Backup restore identity mismatch")
		}
		stage := *version.BackupOriginalPath
		restoreRoot := scope.Root
		if referenceWithin(scope.HistoricalRoot, stage) {
			restoreRoot = scope.HistoricalRoot
		}
		restoredSignature, e := s.files.RestoreWorkerIphoneReferenceUpload(ctx, restoreRoot, stage, phone)
		if e != nil {
			return e
		}
		own, e := s.files.CreateWorkerIphoneReferenceSnapshot(ctx, config.SnapshotRoot, stage, version.ID, referenceChecksum(version.BackupChecksum))
		if e != nil {
			return e
		}
		current, e := s.files.WorkerIphoneReferenceSignature(ctx, stage)
		if e != nil {
			return e
		}
		if restoredSignature != current {
			return errors.New("Restored upload changed before commit")
		}
		if e = tx.RestoreReference(ctx, version.ID, stage, version.BackupChecksum); e != nil {
			return e
		}
		if e = tx.RecordReferenceSnapshot(ctx, ports.WorkerIphoneReferenceSnapshotInput{SourceID: version.ID, OwnerID: scope.OwnerID, LibraryID: scope.LibraryID, SourcePath: stage, Checksum: version.BackupChecksum, Path: own.Path, Signature: own.Signature}); e != nil {
			return e
		}
		if e = tx.ReferenceExifSize(ctx, version.ID, int64(len(phone))); e != nil {
			return e
		}
		outcome = "restored"
		return nil
	})
	if err != nil {
		return "", err
	}
	return outcome, nil
}
