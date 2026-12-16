package postgres

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

type graphFiles interface {
	ResearchRevision() string
	LoadGraph(string, any) error
	SaveGraph(string, any) error
}
type graphResult struct {
	edges  []domain.PeopleEdge
	failed bool
}
type graphRuntime struct{ published sync.Map }
type graphJob struct {
	state    *graphSnapshot
	next     time.Time
	failures int
	token    string
}

const graphOwners = `SELECT m."userId"::text,m."updateId"::text FROM user_metadata m
 JOIN "user" u ON u.id=m."userId" AND u."deletedAt" IS NULL
 WHERE m.key='fork-browse:people-graph' AND coalesce(m.value->>'self','')<>''
 AND EXISTS(SELECT 1 FROM person p WHERE p."ownerId"=m."userId" AND p."personGroupId"::text=m.value->>'self' AND NOT p."isHidden")
 AND NOT EXISTS(SELECT 1 FROM user_metadata i WHERE i."userId"=m."userId" AND i.key='fork-browse:people-ignored' AND i.value->>(m.value->>'self')='true')`

// nil 表示排队中，空数组表示未启用或已完成但没有证据。请求只读已发布快照。
func (s *MediaStore) PeopleGraph(ctx context.Context, owner string) ([]domain.PeopleEdge, error) {
	var active bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS("+graphOwners+` AND m."userId"=$1)`, owner).Scan(&active)
	if err != nil {
		return nil, err
	}
	if !active {
		return []domain.PeopleEdge{}, nil
	}
	v, ok := s.graph.published.Load(owner)
	if !ok {
		return nil, nil
	}
	r := v.(graphResult)
	if r.failed {
		return nil, &domain.Fault{Kind: domain.Unavailable, Message: "People graph unavailable"}
	}
	return r.edges, nil
}

func (s *MediaStore) StartPeopleGraph(ctx context.Context, files graphFiles) {
	go func() {
		jobs := map[string]*graphJob{}
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := s.graphTail(ctx, files, jobs); err != nil && ctx.Err() == nil {
				slog.Warn("People graph scheduler deferred", "error", err)
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Minute):
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *MediaStore) graphTail(ctx context.Context, files graphFiles, jobs map[string]*graphJob) error {
	rows, err := s.pool.Query(ctx, graphOwners)
	if err != nil {
		return err
	}
	active := map[string]string{}
	var owner, token string
	_, err = pgx.ForEachRow(rows, []any{&owner, &token}, func() error { active[owner] = token; return nil })
	if err != nil {
		return err
	}
	for id := range jobs {
		if active[id] == "" {
			delete(jobs, id)
			s.graph.published.Delete(id)
		}
	}
	for id, version := range active {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		j := jobs[id]
		if j == nil || j.failures >= 3 && version != j.token {
			j = &graphJob{}
			jobs[id] = j
			s.graph.published.Delete(id)
		}
		if j.failures >= 3 || time.Now().Before(j.next) {
			continue
		}
		run, cancel := context.WithTimeout(ctx, 3*time.Minute)
		err = s.runGraph(run, files, id, j)
		cancel()
		if errors.Is(err, errGraphWaiting) {
			continue
		}
		if err != nil {
			j.state = nil
			j.failures++
			j.token = version
			j.next = time.Now().Add(time.Duration(j.failures) * time.Minute)
			if j.failures >= 3 {
				s.graph.published.Store(id, graphResult{failed: true})
			}
			slog.Warn("People graph DAG deferred", "attempt", j.failures, "error", err)
			continue
		}
		j.failures = 0
		j.next = time.Now().Add(time.Minute)
	}
	return nil
}

var errGraphWaiting = errors.New("waiting for portrait index")

func (s *MediaStore) runGraph(ctx context.Context, files graphFiles, owner string, j *graphJob) error {
	cold := j.state == nil
	if cold {
		j.state = &graphSnapshot{}
		if err := files.LoadGraph(owner, j.state); err != nil {
			return err
		}
	}
	st := j.state
	initial := st.Cursor == ""
	// 首次建图和常规增量仍在构图索引之后。重启时已有游标的快照可先恢复，
	// 但必须先回放删除、隐藏等变化并复核账号绑定，不能直接发布磁盘旧数据。
	if (!cold || initial) && files.ResearchRevision() != "" && s.Portraits != nil {
		if _, err := s.Portraits(owner); err != nil {
			if initial {
				j.state = nil
			}
			return errGraphWaiting
		}
	}
	changes, cursor, ignored, err := s.graphDelta(ctx, owner, st)
	if err != nil {
		return err
	}
	n := st.update(changes)
	st.Cursor = cursor
	st.Ignored = ignored
	if !cold && n == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var active bool
	if err := s.pool.QueryRow(ctx, "SELECT EXISTS("+graphOwners+` AND m."userId"=$1)`, owner).Scan(&active); err != nil {
		return err
	}
	if !active {
		return errors.New("graph binding removed")
	}
	if initial || n > 0 {
		if err := files.SaveGraph(owner, st); err != nil {
			return err
		}
	}
	edges := st.edges()
	if err := s.graphPlaces(ctx, owner, edges); err != nil {
		return err
	}
	s.graph.published.Store(owner, graphResult{edges: edges})
	slog.Info("People graph DAG published", "initial", initial, "days", n, "edges", len(edges))
	return nil
}
