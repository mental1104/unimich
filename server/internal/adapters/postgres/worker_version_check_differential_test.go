package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/versioncheck"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// versionBoundary 记录真实元数据读写和同步通知边界；HTTP 仍经真实 Source/服务器执行。
type versionBoundary struct {
	*IdentityStore
	reads                 []string
	writes, notifications []any
	notifyError           bool
}

// ServerMetadata 统计配置加载真实读取，委托原 SQL，不模拟缓存命中。
func (b *versionBoundary) ServerMetadata(ctx context.Context, key string) (json.RawMessage, error) {
	b.reads = append(b.reads, key)
	return b.IdentityStore.ServerMetadata(ctx, key)
}

// ReadWorkerVersionState 统计原版本状态读取；保留实际数据库错误。
func (b *versionBoundary) ReadWorkerVersionState(ctx context.Context) (json.RawMessage, error) {
	b.reads = append(b.reads, "version-check-state")
	return b.IdentityStore.ReadWorkerVersionState(ctx)
}

// SaveWorkerVersionState 记录写入尝试，实际故障由隔离数据库触发器产生。
func (b *versionBoundary) SaveWorkerVersionState(ctx context.Context, value json.RawMessage) error {
	b.writes = append(b.writes, map[string]any{"key": "version-check-state", "value": value})
	return b.IdentityStore.SaveWorkerVersionState(ctx, value)
}

// NotifyWorkerNewRelease 仅同步通知为记录器，notifyError 不冒充真实 Redis 断线。
func (b *versionBoundary) NotifyWorkerNewRelease(_ context.Context, value domain.ReleaseNotification) error {
	if b.notifyError {
		return errors.New("version fixture notification failure")
	}
	b.notifications = append(b.notifications, map[string]any{"event": "on_new_release", "data": []any{value}})
	return nil
}

// TestWorkerVersionCheckAgainstTypeScript 的 t 对照真实配置缓存、SQL、HTTP 及通知协议终态；仅专属 loopback 库。
func TestWorkerVersionCheckAgainstTypeScript(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_VERSION_CHECK_REFERENCE")
	if dsn == "" || path == "" || os.Getenv("UNIMICH_WORKER_VERSION_CHECK_TEST") != "isolated" {
		t.Skip("Run isolated version check differential")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Kind, Now, StateSQL, ReadFailSetup, ReadFailRestore string
		Cases                                               []struct {
			Name, Setup, Release                                              string
			Production                                                        *bool
			Status, Advance                                                   int
			BadJSON, Redirect, ReadError, NotifyError, Change, Clear, Refresh bool
			Body                                                              json.RawMessage
			Steps                                                             []struct {
				Outcome, Error                  string
				Reads                           []string
				Writes, Notifications, Requests []any
				State                           any
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_worker_version_check" || len(reference.Cases) != 47 {
		t.Fatal("Invalid version check reference")
	}
	initial, err := time.Parse(time.RFC3339Nano, reference.Now)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := versioncheck.NewRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, fixture.Setup); err != nil {
				t.Fatal(err)
			}
			var current atomic.Int64
			current.Store(initial.UnixMilli())
			var requestMutex sync.Mutex
			requests := []any{}
			server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				query := map[string][]string{}
				for key, values := range request.URL.Query() {
					query[key] = values
				}
				requestMutex.Lock()
				requests = append(requests, map[string]any{"method": request.Method, "path": request.URL.Path, "query": query})
				requestMutex.Unlock()
				if fixture.Redirect && request.URL.Path == "/redirect" {
					response.Header().Set("Location", "/version?from=redirect")
					response.WriteHeader(302)
					return
				}
				current.Add(int64(fixture.Advance))
				response.Header().Set("Content-Type", "application/json")
				status := fixture.Status
				if status == 0 {
					status = 200
				}
				response.WriteHeader(status)
				if fixture.BadJSON {
					_, _ = response.Write([]byte("{broken"))
					return
				}
				body := fixture.Body
				if len(body) == 0 {
					release := fixture.Release
					if release == "" {
						release = "3.4.3"
					}
					body, _ = json.Marshal(map[string]any{"version": release, "published_at": "2026-12-01T00:00:00Z"})
				}
				_, _ = response.Write(body)
			}))
			defer server.Close()
			boundary := &versionBoundary{IdentityStore: NewIdentityStore(pool), notifyError: fixture.NotifyError}
			info, err := application.NewServerInfo(boundary, nil, nil, application.ServerEnvironment{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			environment := "production"
			if fixture.Production != nil && !*fixture.Production {
				environment = "development"
			}
			endpoint := server.URL + "/version?existing=1"
			if fixture.Redirect {
				endpoint = server.URL + "/redirect?existing=1"
			}
			service := application.NewWorkerVersionCheck(environment, info, boundary, versioncheck.NewSource(server.Client(), endpoint), rules, boundary, func() time.Time { return time.UnixMilli(current.Load()).UTC() })
			for index, step := range fixture.Steps {
				boundary.reads = []string{}
				boundary.writes = []any{}
				boundary.notifications = []any{}
				requestMutex.Lock()
				requests = []any{}
				requestMutex.Unlock()
				if index == 1 && fixture.Change {
					if _, err := pool.Exec(ctx, `UPDATE system_metadata SET value='{"newVersionCheck":{"enabled":true,"channel":"stable"}}'::jsonb WHERE key='system-config'`); err != nil {
						t.Fatal(err)
					}
					if fixture.Clear {
						if err := info.ClearWorkerConfigurationCache(ctx); err != nil {
							t.Fatal(err)
						}
					}
					if fixture.Refresh {
						if _, err := info.WorkerConfiguration(ctx, false); err != nil {
							t.Fatal(err)
						}
					}
				}
				if fixture.ReadError {
					if _, err := pool.Exec(ctx, reference.ReadFailSetup); err != nil {
						t.Fatal(err)
					}
				}
				outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "VersionCheck"})
				message := ""
				if err != nil {
					message = err.Error()
				}
				if fixture.ReadError {
					if _, err := pool.Exec(ctx, reference.ReadFailRestore); err != nil {
						t.Fatal(err)
					}
				}
				if string(outcome) != step.Outcome || message != step.Error {
					t.Fatalf("Version outcome mismatch: %q %q want %q %q", outcome, message, step.Outcome, step.Error)
				}
				if !reflect.DeepEqual(boundary.reads, step.Reads) || !reflect.DeepEqual(deletionJSON(t, boundary.writes), step.Writes) || !reflect.DeepEqual(deletionJSON(t, boundary.notifications), step.Notifications) {
					t.Fatalf("Version boundary mismatch: reads=%v writes=%v notifications=%v", boundary.reads, deletionJSON(t, boundary.writes), deletionJSON(t, boundary.notifications))
				}
				requestMutex.Lock()
				actualRequests := deletionJSON(t, requests)
				requestMutex.Unlock()
				if !reflect.DeepEqual(actualRequests, step.Requests) {
					t.Fatalf("HTTP requests mismatch: %v want %v", actualRequests, step.Requests)
				}
				var state json.RawMessage
				if err := pool.QueryRow(ctx, reference.StateSQL).Scan(&state); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(deletionJSON(t, state), step.State) {
					t.Fatalf("Version database mismatch: %s", state)
				}
			}
		})
	}
}
