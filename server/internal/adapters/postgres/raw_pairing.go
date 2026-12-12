package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/history"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

var indexedPairStem = regexp.MustCompile("^[A-Za-z0-9_-]{5,}$")

// 保留 nikonPairing 的队列名、任务键、锁和原有客户端事件。
type RawPairingStore struct {
	pool *pgxpool.Pool
	text ports.RawPairingText
}

func NewRawPairingStore(pool *pgxpool.Pool, text ports.RawPairingText) *RawPairingStore {
	return &RawPairingStore{pool, text}
}

// 视觉比较在事务外进行。入锁后重新读取完整的判断依据和成员归属。
func (s *RawPairingStore) AutoStackRawPair(ctx context.Context, assetID, ownerID string) (result string, err error) {
	defer func() { err = workerStoreFailure(err) }()
	q := sqlcgen.New(s.pool)
	args := sqlcgen.PhotoPairRowsParams{OwnerID: ownerID, Ids: []string{assetID}}
	rows, e := q.PhotoPairRows(ctx, args)
	if e != nil || len(rows) != 1 {
		return "", e
	}
	a := rows[0]
	t := a.FileCreatedAt
	if a.DateTimeOriginal != nil {
		t = *a.DateTimeOriginal
	}
	root := rootName(a)
	pattern := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(root) + "%"
	nearby := sqlcgen.PhotoPairNearbyParams{OwnerID: ownerID, LibraryID: a.LibraryId, IsExternal: a.IsExternal, Visibility: a.Visibility, StartAt: t.Add(-2 * time.Second), EndAt: t.Add(2 * time.Second), Pattern: pattern}
	var ids []string
	if indexedPairStem.MatchString(root) {
		ids, e = q.PhotoPairNearbyIndexed(ctx, sqlcgen.PhotoPairNearbyIndexedParams(nearby))
	} else {
		ids, e = q.PhotoPairNearby(ctx, nearby)
	}
	if e != nil || len(ids) >= 129 {
		return "", e
	}
	args.Ids = ids
	candidates, e := q.PhotoPairRows(ctx, args)
	if e != nil {
		return "", e
	}
	// 同次入库优先同名 RAW 互补对。多个同等可信的对象不任取第一个。
	var raw, visual []photo
	choices := history.Try(ctx, assetID, history.Pair, func() ([]byte, error) { return json.Marshal(append([]photo{a}, candidates...)) }, len(candidates))
	for i, b := range candidates {
		reason := ""
		if len(choices) != len(candidates) {
			reason = comparePair(a, b)
		} else if choices[i] == 1 {
			reason = "raw"
		} else if choices[i] == 2 {
			reason = "visual"
		}
		if reason != "" && comparePair(a, b) != reason {
			return "", errors.New("history candidate mismatch")
		}
		switch reason {
		case "raw":
			raw = append(raw, b)
		case "visual":
			visual = append(visual, b)
		}
	}
	var b photo
	switch {
	case len(raw) == 1:
		b = raw[0]
	case len(raw) == 0 && len(visual) == 1:
		b = visual[0]
		ok, e := verifyPreviews(history.WithID(ctx, assetID), q, []string{a.ID, b.ID})
		if !ok || e != nil {
			return "", e
		}
	default:
		return "", nil
	}
	if rawExt.MatchString(a.OriginalFileName) {
		a, b = b, a
	} else if !rawExt.MatchString(b.OriginalFileName) {
		order, e := s.text.SortedIndices(ctx, []string{a.OriginalPath, b.OriginalPath})
		if e != nil {
			return "", e
		}
		if len(order) != 2 || order[0] < 0 || order[0] > 1 {
			return "", errors.New("invalid photo order")
		}
		if order[0] == 1 {
			a, b = b, a
		}
	}
	return commitPhotoPair(ctx, s.pool, ownerID, a, b)
}

func commitPhotoPair(ctx context.Context, pool *pgxpool.Pool, owner string, a, b photo) (string, error) {
	tx, e := pool.Begin(ctx)
	if e != nil {
		return "", e
	}
	defer tx.Rollback(context.Background())
	q := sqlcgen.New(tx)
	if e = q.LockRawPairOwner(ctx, owner); e != nil {
		return "", e
	}
	ids := []string{a.ID, b.ID}
	locked, e := q.LockPhotoPair(ctx, sqlcgen.LockPhotoPairParams{Ids: ids, OwnerID: owner})
	if e != nil || len(locked) != 2 {
		return "", e
	}
	rows, e := q.PhotoPairRows(ctx, sqlcgen.PhotoPairRowsParams{OwnerID: owner, Ids: ids})
	if e != nil || len(rows) != 2 {
		return "", e
	}
	if rows[0].ID != a.ID {
		rows[0], rows[1] = rows[1], rows[0]
	}
	if !reflect.DeepEqual(a, rows[0]) || !reflect.DeepEqual(b, rows[1]) || comparePair(a, b) == "" {
		return "", nil
	}
	existing := []string{}
	for _, p := range rows {
		if p.StackId != nil {
			existing = append(existing, *p.StackId)
		}
	}
	stacks, e := q.RawPairExistingStacks(ctx, sqlcgen.RawPairExistingStacksParams{StackIds: existing, AssetIds: ids})
	if e != nil {
		return "", e
	}
	target := ""
	// 已有主图即使没有 stackId 也会被查到。绝不搬移整组或替换已有封面。
	if len(stacks) > 1 {
		return "", nil
	}
	if len(stacks) == 1 {
		if stacks[0].OwnerId != owner || len(existing) > 0 && existing[0] != stacks[0].ID {
			return "", nil
		}
		target = stacks[0].ID
	} else {
		if len(existing) > 0 {
			return "", nil
		}
		target, e = q.CreateRawPairStack(ctx, sqlcgen.CreateRawPairStackParams{OwnerID: owner, PrimaryID: a.ID})
		if errors.Is(e, pgx.ErrNoRows) {
			return "", nil
		}
		if e != nil {
			return "", e
		}
	}
	n, e := q.AssignRawPairUnstacked(ctx, sqlcgen.AssignRawPairUnstackedParams{TargetID: &target, ChangedAt: time.Now().Truncate(time.Millisecond), AssetIds: ids})
	if e != nil {
		return "", e
	}
	if n != int64(2-len(existing)) {
		return "", errors.New("photo membership changed")
	}
	return target, tx.Commit(ctx)
}

// CompareHistory 使用相同判定器，返回候选位置对应的分类，不能指定待写入的资产 ID。
func CompareHistory(input []byte) []byte {
	var rows []photo
	if json.Unmarshal(input, &rows) != nil || len(rows) < 2 || len(rows) > 129 {
		return nil
	}
	out := make([]byte, len(rows)-1)
	for i, b := range rows[1:] {
		switch comparePair(rows[0], b) {
		case "raw":
			out[i] = 1
		case "visual":
			out[i] = 2
		}
	}
	return out
}
