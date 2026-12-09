package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerWorkflowRun 在 ctx 下读取启用工作流；源不存在或停用时不执行、不记日志。
func (s *IdentityStore) WorkerWorkflowRun(ctx context.Context, id string) (*ports.WorkerWorkflowRun, error) {
	raw, err := s.queries.WorkerWorkflowRun(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out ports.WorkerWorkflowRun
	err = json.Unmarshal(raw, &out)
	return &out, err
}

// WorkerWorkflowAsset 保留嵌套 PG JSON 字段，将顶层 Date 转为 Node Date.toJSON 的 UTC 毫秒格式。
func (s *IdentityStore) WorkerWorkflowAsset(ctx context.Context, id, trigger string) (json.RawMessage, error) {
	value, err := s.queries.WorkerWorkflowAsset(ctx, sqlcgen.WorkerWorkflowAssetParams{ID: id, Trigger: trigger})
	if err != nil {
		return nil, err
	}
	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		raw, err = json.Marshal(v)
		if err != nil {
			return nil, err
		}
	}
	var out map[string]json.RawMessage
	if err = json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	for _, key := range []string{"createdAt", "updatedAt", "deletedAt", "fileCreatedAt", "fileModifiedAt", "localDateTime"} {
		if len(out[key]) == 0 || string(out[key]) == "null" {
			continue
		}
		var text string
		if json.Unmarshal(out[key], &text) == nil {
			var parsed time.Time
			parsed, err = time.Parse(time.RFC3339Nano, text)
			if err != nil {
				return nil, err
			}
			out[key], _ = json.Marshal(parsed.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z"))
		}
	}
	return json.Marshal(out)
}

// WorkerWorkflowConfig 在 ctx 下单独写回已执行步骤的配置，不改步骤顺序或方法关联。
func (s *IdentityStore) WorkerWorkflowConfig(ctx context.Context, id string, value json.RawMessage) error {
	return s.queries.WorkerWorkflowConfig(ctx, sqlcgen.WorkerWorkflowConfigParams{ID: id, Config: value})
}

// WorkerWorkflowLog 在 ctx 下插入真实 runID 的执行结果，step=nil 保持原 completed 日志的 null。
func (s *IdentityStore) WorkerWorkflowLog(ctx context.Context, workflow string, step *string, entity, run, result string) error {
	return s.queries.WorkerWorkflowLog(ctx, sqlcgen.WorkerWorkflowLogParams{WorkflowID: workflow, StepID: step, EntityID: entity, RunID: run, Result: result})
}

// WorkerWorkflowPlugins 在 ctx 下读取原 WASM 和方法能力，不根据公开目录或磁盘猜测数据库状态。
func (s *IdentityStore) WorkerWorkflowPlugins(ctx context.Context) ([]ports.WorkerWorkflowPlugin, error) {
	rows, err := s.queries.WorkerWorkflowPlugins(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ports.WorkerWorkflowPlugin, 0, len(rows))
	for _, row := range rows {
		p := ports.WorkerWorkflowPlugin{ID: row.ID, Name: row.Name, Version: row.Version, Wasm: row.WasmBytes}
		if err = json.Unmarshal(row.Methods, &p.Methods); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// LockWorkerWorkflowImport 持有同一专用连接的原 666 会话锁，退出时即使任务取消也释放锁；释放失败销毁连接。
func (s *IdentityStore) LockWorkerWorkflowImport(ctx context.Context, callback func(context.Context) error) (result error) {
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	q := sqlcgen.New(connection)
	if err = q.WorkerWorkflowImportLock(ctx); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := q.WorkerWorkflowImportUnlock(cleanup); err != nil {
			_ = connection.Conn().Close(cleanup)
			result = errors.Join(result, err)
		}
	}()
	return callback(ctx)
}

// WorkerWorkflowManifestKnown 在ctx下按原始清单摘要判定跳过，不重新计算 WASM 摘要。
func (s *IdentityStore) WorkerWorkflowManifestKnown(ctx context.Context, hash []byte) (bool, error) {
	return s.queries.WorkerWorkflowManifestKnown(ctx, hash)
}

// ImportWorkerWorkflowPlugin 在ctx控制的原事务中升级插件、条件prune及批量方法；重复方法导致整个事务回滚。
func (s *IdentityStore) ImportWorkerWorkflowPlugin(ctx context.Context, raw json.RawMessage, wasm, hash []byte) error {
	var manifest struct {
		Name, Title, Description, Author, Version string
		Templates                                 json.RawMessage
		Methods                                   []json.RawMessage
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	q := sqlcgen.New(tx)
	id, err := q.WorkerWorkflowImportPlugin(ctx, sqlcgen.WorkerWorkflowImportPluginParams{Name: manifest.Name, Title: manifest.Title, Description: manifest.Description, Author: manifest.Author, Version: manifest.Version, Templates: manifest.Templates, Wasm: wasm, Hash: hash})
	if err != nil {
		return err
	}
	if len(manifest.Methods) > 0 {
		names := make([]string, 0, len(manifest.Methods))
		for _, method := range manifest.Methods {
			var value struct{ Name string }
			if err = json.Unmarshal(method, &value); err != nil {
				return err
			}
			names = append(names, value.Name)
		}
		if err = q.WorkerWorkflowPruneMethods(ctx, sqlcgen.WorkerWorkflowPruneMethodsParams{PluginID: id, Names: names}); err != nil {
			return err
		}
		methods, err := json.Marshal(manifest.Methods)
		if err != nil {
			return err
		}
		if err = q.WorkerWorkflowImportMethods(ctx, sqlcgen.WorkerWorkflowImportMethodsParams{PluginID: id, Methods: methods}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
