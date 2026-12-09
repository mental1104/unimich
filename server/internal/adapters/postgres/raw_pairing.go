package postgres

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

var rawPairExtension = regexp.MustCompile(`(?i)[.](nef|dng|jpe?g|heic|heif)$`)
var rawPairRendered = regexp.MustCompile(`(?i)[.](jpe?g|heic|heif)$`)

// RawPairingStore 专门维护自动 RAW/成片归组事务；不修改已有手工叠放 API 或媒体文件。
type RawPairingStore struct {
	pool *pgxpool.Pool
	text ports.RawPairingText
}

// NewRawPairingStore 借用 pool/text；沿用原 PostgreSQL 锁和同版 ICU，不启动任务或迁移。
func NewRawPairingStore(pool *pgxpool.Pool, text ports.RawPairingText) *RawPairingStore {
	return &RawPairingStore{pool: pool, text: text}
}

// rawPairDirectory 保留原 slash 与 JS slice 语义，不以 filepath.Dir 清理或规范化路径。
func rawPairDirectory(value string) string {
	index := strings.LastIndexByte(value, '/')
	if index >= 0 {
		return value[:index]
	}
	units := utf16.Encode([]rune(value))
	if len(units) == 0 {
		return ""
	}
	return string(utf16.Decode(units[:len(units)-1]))
}

// rawPairStem 仅移除原正则的最后一个非空扩展名，不改变大小写或目录分隔。
func rawPairStem(value string) string {
	index := strings.LastIndexByte(value, '.')
	if index >= 0 && index < len(value)-1 {
		return value[:index]
	}
	return value
}

// AutoStackRawPair 在 ctx 下复现原相同文件名或相机/时间匹配、同用户事务串行与已有叠放合并。
// 空 ID 表示无变化；所有数据库与 ICU 错误都回滚，成功后仅返回实际目标 ID，不发送通知。
func (s *RawPairingStore) AutoStackRawPair(ctx context.Context, assetID, ownerID string) (result string, err error) {
	defer func() { err = workerStoreFailure(err) }()
	q := sqlcgen.New(s.pool)
	anchor, err := q.RawPairAnchor(ctx, sqlcgen.RawPairAnchorParams{AssetID: assetID, OwnerID: ownerID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !rawPairExtension.MatchString(anchor.OriginalFileName) || (anchor.Visibility != "timeline" && anchor.Visibility != "archive") {
		return "", nil
	}
	lower, err := s.text.Lower(ctx, []string{rawPairDirectory(anchor.OriginalPath), rawPairStem(anchor.OriginalFileName)})
	if err != nil {
		return "", err
	}
	if len(lower) != 2 {
		return "", errors.New("invalid raw pairing lowercase result")
	}
	directory, stem := lower[0], lower[1]
	paths := []string{}
	for _, extension := range []string{"nef", "dng", "jpg", "jpeg", "heic", "heif"} {
		paths = append(paths, directory+"/"+stem+"."+extension)
	}
	var captured *time.Time
	if anchor.DateTimeOriginal != nil {
		value := anchor.DateTimeOriginal.Truncate(time.Millisecond)
		captured = &value
	}
	camera := anchor.Model != nil && *anchor.Model != "" && captured != nil
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(context.Background())
	q = q.WithTx(tx)
	if err := q.LockRawPairOwner(ctx, ownerID); err != nil {
		return "", err
	}
	candidates, err := q.RawPairCandidates(ctx, sqlcgen.RawPairCandidatesParams{OwnerID: ownerID, LibraryID: anchor.LibraryId, IsExternal: anchor.IsExternal, Visibility: anchor.Visibility, CandidatePaths: paths, MatchCamera: camera, Model: anchor.Model, CapturedAt: captured})
	if err != nil {
		return "", err
	}
	inputs := []string{}
	eligible := []sqlcgen.RawPairCandidatesRow{}
	for _, candidate := range candidates {
		if rawPairExtension.MatchString(candidate.OriginalFileName) {
			eligible = append(eligible, candidate)
			inputs = append(inputs, rawPairDirectory(candidate.OriginalPath), rawPairStem(candidate.OriginalFileName))
		}
	}
	if len(eligible) < 2 {
		return "", nil
	}
	names, err := s.text.Lower(ctx, inputs)
	if err != nil {
		return "", err
	}
	if len(names) != len(inputs) {
		return "", errors.New("invalid raw pairing candidate names")
	}
	paired := []sqlcgen.RawPairCandidatesRow{}
	hasAnchor := false
	for i, candidate := range eligible {
		sameName := names[2*i] == directory && names[2*i+1] == stem
		sameCamera := camera && candidate.Model != nil && *candidate.Model == *anchor.Model && candidate.DateTimeOriginal != nil && candidate.DateTimeOriginal.UnixMilli() == anchor.DateTimeOriginal.UnixMilli()
		if sameName || sameCamera {
			paired = append(paired, candidate)
			hasAnchor = hasAnchor || candidate.ID == assetID
		}
	}
	if len(paired) < 2 || !hasAnchor {
		return "", nil
	}
	ids := make([]string, 0, len(paired))
	stackIDs := []string{}
	seen := map[string]bool{}
	for _, candidate := range paired {
		ids = append(ids, candidate.ID)
		if candidate.StackId != nil && !seen[*candidate.StackId] {
			stackIDs = append(stackIDs, *candidate.StackId)
			seen[*candidate.StackId] = true
		}
	}
	stacks, err := q.RawPairExistingStacks(ctx, sqlcgen.RawPairExistingStacksParams{StackIds: stackIDs, AssetIds: ids})
	if err != nil {
		return "", err
	}
	for _, stack := range stacks {
		if stack.OwnerId != ownerID {
			return "", nil
		}
	}
	target := ""
	if len(stacks) > 0 {
		target = stacks[0].ID
	}
	if len(stacks) == 1 {
		unchanged := true
		for _, candidate := range paired {
			unchanged = unchanged && candidate.StackId != nil && *candidate.StackId == target
		}
		if unchanged {
			return "", nil
		}
	}
	paths = paths[:0]
	for _, candidate := range paired {
		paths = append(paths, candidate.OriginalPath)
	}
	indices, err := s.text.SortedIndices(ctx, paths)
	if err != nil {
		return "", err
	}
	if len(indices) != len(paired) {
		return "", errors.New("invalid raw pairing sort result")
	}
	preferred := ""
	for _, index := range indices {
		if index < 0 || index >= len(paired) {
			return "", errors.New("invalid raw pairing sort index")
		}
		if preferred == "" {
			preferred = paired[index].ID
		}
		if rawPairRendered.MatchString(paired[index].OriginalFileName) {
			preferred = paired[index].ID
			break
		}
	}
	if target == "" {
		target, err = q.CreateRawPairStack(ctx, sqlcgen.CreateRawPairStackParams{OwnerID: ownerID, PrimaryID: preferred})
		if errors.Is(err, pgx.ErrNoRows) {
			conflict, conflictErr := q.RawPairConflictingStack(ctx, preferred)
			if errors.Is(conflictErr, pgx.ErrNoRows) {
				return "", nil
			}
			if conflictErr != nil {
				return "", conflictErr
			}
			if conflict.OwnerId != ownerID {
				return "", nil
			}
			target = conflict.ID
		} else if err != nil {
			return "", err
		}
	}
	sources := []string{}
	for _, stack := range stacks {
		if stack.ID != target {
			sources = append(sources, stack.ID)
		}
	}
	if len(sources) > 0 {
		if err := q.MoveRawPairStackMembers(ctx, sqlcgen.MoveRawPairStackMembersParams{TargetID: &target, SourceIds: sources, ChangedAt: time.Now().Truncate(time.Millisecond)}); err != nil {
			return "", err
		}
		if err := q.DeleteStacks(ctx, sources); err != nil {
			return "", err
		}
	}
	if err := q.AssignRawPairUnstacked(ctx, sqlcgen.AssignRawPairUnstackedParams{TargetID: &target, AssetIds: ids, ChangedAt: time.Now().Truncate(time.Millisecond)}); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return target, nil
}
