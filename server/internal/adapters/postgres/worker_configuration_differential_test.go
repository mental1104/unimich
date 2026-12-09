package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
)

// configurationFixture 保存原配置钩子轨迹及缓存摘要；模型配置和队列并发是明确端口记录，不伪装真实预测。
type configurationFixture struct {
	Name, Setup, Env, FailPhase, Fail, InitError, UpdateError string
	ReadError                                                 bool
	Initial, UpdatePayload, Stored, Before, After             map[string]any
	InitialTrace, UpdateTrace, AfterTrace                     [][]any
}

// configurationProbe 嵌入真实 PG 存储并跟踪核心 hook 顺序；每个场景独立 ServerInfo 缓存。
type configurationProbe struct {
	*IdentityStore
	info    *application.ServerInfo
	fixture configurationFixture
	phase   string
	trace   [][]any
	model   domain.MachineLearningEndpoints
}

// record 记录 stage/values，命中故障时立即停止，保留已执行的设置前缀。
func (p *configurationProbe) record(stage string, values ...any) error {
	p.trace = append(p.trace, append([]any{stage}, values...))
	if p.fixture.FailPhase == p.phase && p.fixture.Fail == stage {
		return fmt.Errorf("configuration fixture %s failure", stage)
	}
	return nil
}

// ServerMetadata 记录真实配置读取；SQL 错误仍保留 pgconn 类型，测试只规范化比较原服务端 message。
func (p *configurationProbe) ServerMetadata(ctx context.Context, key string) (json.RawMessage, error) {
	p.trace = append(p.trace, []any{"read"})
	return p.IdentityStore.ServerMetadata(ctx, key)
}

// WorkerConfiguration 委托共享缓存，不额外记录缓存命中或修改返回对象。
func (p *configurationProbe) WorkerConfiguration(ctx context.Context, cached bool) (map[string]any, error) {
	return p.info.WorkerConfiguration(ctx, cached)
}

// ClearWorkerConfigurationCache 只失效现有快照，不能将事件 payload 当作存储读取结果。
func (p *configurationProbe) ClearWorkerConfigurationCache(ctx context.Context) error {
	return p.info.ClearWorkerConfigurationCache(ctx)
}

// ConfigureWorkerLogging 记录已计算的原有效等级，保持 disabled=false 的空等级语义。
func (p *configurationProbe) ConfigureWorkerLogging(_ context.Context, settings domain.WorkerLogSettings) error {
	return p.record("log", settings.Level, settings.Enabled)
}

// Configure 记录模型端口调用和实际投影参数；HTTP/健康循环另有真实客户端验证。
func (p *configurationProbe) Configure(settings domain.MachineLearningEndpoints) error {
	p.model = settings
	return p.record("ml", settings.Enabled, settings.URLs, settings.AvailabilityEnabled)
}

// SetWorkerQueueConcurrency 记录 queue 和实际并发值，不创建消费者或修改 Redis 全局状态。
func (p *configurationProbe) SetWorkerQueueConcurrency(_ context.Context, queue string, value int) error {
	return p.record(queue, value)
}

// configurationValue 将实际值转换为普通 JSON 比较形态，消除 Go int/[]string 与 JSON number/array 的表示差异。
func configurationValue(t *testing.T, value any) any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// configurationSummary 只选择能独立证明缓存新旧版本的字段，不向诊断输出完整可能含凭据的配置。
func configurationSummary(value map[string]any) map[string]any {
	job := value["job"].(map[string]any)
	model := value["machineLearning"].(map[string]any)
	return map[string]any{"background": job["backgroundTask"].(map[string]any)["concurrency"], "logging": value["logging"], "machineLearning": map[string]any{"enabled": model["enabled"], "urls": model["urls"]}}
}

// configurationError 返回与原 pg Error.message 可比的服务端错误；不改变生产错误包装或 SQLSTATE。
func configurationError(err error) string {
	if err == nil {
		return ""
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Message
	}
	return err.Error()
}

// TestWorkerConfigurationAgainstTypeScript 的 t 对照原核心 ConfigInit/远端 ConfigUpdate 顺序、部分失败和真实缓存。
func TestWorkerConfigurationAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_CONFIGURATION_TEST") != "isolated" {
		t.Skip("Run isolated worker configuration harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	raw, err := os.ReadFile(os.Getenv("UNIMICH_WORKER_CONFIGURATION_REFERENCE"))
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases         []configurationFixture
		TimerPolicies []struct{ Value, Interval, Timeout float64 }
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 21 || len(reference.TimerPolicies) != 8 {
		t.Fatal("Incomplete core configuration reference")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	control, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close(ctx)
	newProbe := func(f configurationFixture, pool *pgxpool.Pool) *configurationProbe {
		probe := &configurationProbe{IdentityStore: NewIdentityStore(pool), fixture: f, phase: "init", trace: [][]any{}}
		info, err := application.NewServerInfo(probe, nil, nil, application.ServerEnvironment{MachineLearningEnabled: true, MachineLearningURL: "http://immich-machine-learning:3003"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		probe.info = info
		return probe
	}
	for _, f := range reference.Cases {
		t.Run(f.Name, func(t *testing.T) {
			if _, err := control.Exec(ctx, f.Setup); err != nil {
				t.Fatal(err)
			}
			pool, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			probe := newProbe(f, pool)
			lifecycle := application.NewWorkerConfigurationLifecycle(probe, probe, probe, probe, f.Env)
			message := configurationError(lifecycle.Initialize(ctx))
			if message != f.InitError || !reflect.DeepEqual(configurationValue(t, probe.trace), configurationValue(t, f.InitialTrace)) {
				t.Fatalf("Initial configuration mismatch: %q %v want %q %v", message, probe.trace, f.InitError, f.InitialTrace)
			}
			if f.ReadError {
				return
			}
			stored, err := json.Marshal(f.Stored)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := control.Exec(ctx, "UPDATE system_metadata SET value=$1::jsonb WHERE key='system-config'", stored); err != nil {
				t.Fatal(err)
			}
			cached, err := probe.WorkerConfiguration(ctx, true)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(configurationSummary(cached), f.Before) {
				t.Fatalf("Cache changed before event: %v want %v", configurationSummary(cached), f.Before)
			}
			probe.trace = [][]any{}
			probe.phase = "update"
			message = configurationError(lifecycle.ServerUpdated(ctx, f.UpdatePayload))
			if message != f.UpdateError || !reflect.DeepEqual(configurationValue(t, probe.trace), configurationValue(t, f.UpdateTrace)) {
				t.Fatalf("Updated configuration mismatch: %q %v want %q %v", message, probe.trace, f.UpdateError, f.UpdateTrace)
			}
			probe.trace = [][]any{}
			cached, err = probe.WorkerConfiguration(ctx, true)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(configurationSummary(cached), f.After) || !reflect.DeepEqual(configurationValue(t, probe.trace), configurationValue(t, f.AfterTrace)) {
				t.Fatalf("Cache invalidation mismatch: %v %v want %v %v", configurationSummary(cached), probe.trace, f.After, f.AfterTrace)
			}
		})
	}
	for _, policy := range reference.TimerPolicies {
		t.Run(fmt.Sprintf("timers/%g", policy.Value), func(t *testing.T) {
			if _, err := control.Exec(ctx, "DROP SCHEMA public CASCADE;CREATE SCHEMA public;CREATE TABLE system_metadata(key text PRIMARY KEY,value jsonb)"); err != nil {
				t.Fatal(err)
			}
			var value map[string]any
			data, _ := json.Marshal(reference.Cases[0].Initial)
			if err := json.Unmarshal(data, &value); err != nil {
				t.Fatal(err)
			}
			checks := value["machineLearning"].(map[string]any)["availabilityChecks"].(map[string]any)
			checks["interval"], checks["timeout"] = policy.Value, policy.Value
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := control.Exec(ctx, "INSERT INTO system_metadata VALUES('system-config',$1::jsonb)", data); err != nil {
				t.Fatal(err)
			}
			pool, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			probe := newProbe(configurationFixture{}, pool)
			lifecycle := application.NewWorkerConfigurationLifecycle(probe, probe, probe, probe, "")
			if err := lifecycle.Initialize(ctx); err != nil {
				t.Fatal(err)
			}
			if float64(probe.model.Interval/time.Millisecond) != policy.Interval || float64(probe.model.Timeout/time.Millisecond) != policy.Timeout {
				t.Fatalf("Node timer policy mismatch: %v want %v", probe.model, policy)
			}
		})
	}
}
