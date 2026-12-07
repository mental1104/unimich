package futobackend

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestMain 在明确的子进程标志下运行 FD3 夹具；普通测试不执行任何真实云访问。
func TestMain(m *testing.M) {
	if mode := os.Getenv("UNIMICH_PROXY_FIXTURE"); mode != "" {
		proxyFixture(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// proxyFixture 模拟原生工具的双向控制协议，记录启动配置/后续帧；mode 决定 ready、异常退出或挂起。
func proxyFixture(mode string) {
	control := os.NewFile(3, "fixture-control")
	defer control.Close()
	if mode == "exit" {
		return
	}
	if mode == "invalid" {
		_, _ = io.WriteString(control, "invalid\n")
		return
	}
	if mode == "hang" {
		_, _ = io.Copy(io.Discard, control)
		return
	}
	record, err := os.OpenFile(os.Getenv("UNIMICH_PROXY_RECORD"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(2)
	}
	defer record.Close()
	_ = json.NewEncoder(record).Encode(map[string]string{"api": os.Getenv("RESTIC_PROXY_API_URL"), "rate": os.Getenv("RESTIC_PROXY_THROTTLE_BYTES_PER_SEC"), "quiet": os.Getenv("RESTIC_PROXY_THROTTLE_QUIET_HOURS")})
	_, _ = io.WriteString(control, "{\"address\":\"127.0.0.1:1970\",\"port\":1970}\n")
	scanner := bufio.NewScanner(control)
	for scanner.Scan() {
		_, _ = record.Write(append(scanner.Bytes(), '\n'))
	}
}

// proxyTestPool 为本测试创建真实子进程池；记录只含合成配置，结束必须等所有子进程退出。
func proxyTestPool(t *testing.T, mode string) (*resticProxyPool, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "frames.jsonl")
	t.Setenv("UNIMICH_PROXY_FIXTURE", mode)
	t.Setenv("UNIMICH_PROXY_RECORD", path)
	pool := newResticProxyPool(context.Background(), os.Args[0])
	t.Cleanup(pool.close)
	return pool, path
}

// TestProxyReuseThrottleRestartAndClose 验证并发复用、双向FD3更新、进程退出后重建和关闭回收。
func TestProxyReuseThrottleRestartAndClose(t *testing.T) {
	pool, path := proxyTestPool(t, "ready")
	quiet := "22:00-07:00"
	pool.setBandwidth(domain.FutoBandwidth{BytesPerSec: 1970, QuietHours: &quiet})
	var tasks sync.WaitGroup
	for range 8 {
		tasks.Go(func() {
			endpoint, err := pool.endpoint(context.Background(), "https://synthetic.invalid/api", "repository1970", "token1970")
			if err != nil || endpoint != "rest:http://repository1970:token1970@127.0.0.1:1970" {
				t.Error("unexpected proxy endpoint")
			}
		})
	}
	tasks.Wait()
	pool.setBandwidth(domain.FutoBandwidth{BytesPerSec: 0})
	deadline := time.Now().Add(3 * time.Second)
	var lines []string
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(path)
		lines = strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(lines) != 2 || lines[0] != `{"api":"https://synthetic.invalid/api","quiet":"22:00-07:00","rate":"1970"}` || lines[1] != `{"throttle":{"bytesPerSec":0,"quietHours":""},"type":"throttle"}` {
		t.Fatal("startup or live throttle frame mismatch")
	}
	old := pool.processes["https://synthetic.invalid/api"]
	_ = old.command.Process.Kill()
	<-old.done
	if _, err := pool.endpoint(context.Background(), "https://synthetic.invalid/api", "other1970", "token1970"); err != nil {
		t.Fatal(err)
	}
	current := pool.processes["https://synthetic.invalid/api"]
	if current == old {
		t.Fatal("exited proxy was reused")
	}
	pool.close()
	select {
	case <-current.done:
	default:
		t.Fatal("proxy remains alive after close")
	}
	if _, err := pool.endpoint(context.Background(), "https://synthetic.invalid/api", "id", "token"); err == nil {
		t.Fatal("closed pool accepted a new process")
	}
}

// TestProxyFailuresAndCancellation 验证坏ready、提前退出和请求取消均回收子进程，不留下缓存项。
func TestProxyFailuresAndCancellation(t *testing.T) {
	for _, mode := range []string{"invalid", "exit", "hang"} {
		t.Run(mode, func(t *testing.T) {
			pool, _ := proxyTestPool(t, mode)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			if _, err := pool.endpoint(ctx, "http://synthetic.invalid/api", "id", "token"); err == nil || len(pool.processes) != 0 {
				t.Fatal("unsuccessful process was accepted")
			}
		})
	}
}

// TestRepositoryDirectFallback 请求真实本地HTTP提供方，验证缺工具和启动失败仍使用原Cookie获取direct URL。
func TestRepositoryDirectFallback(t *testing.T) {
	for _, mode := range []string{"missing", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "POST" || r.URL.Path != "/api/repository/owned1970/restic" || r.Header.Get("Cookie") != "yucca-access-token=token1970" {
					t.Error("direct fallback request mismatch")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"url":"rest:http://synthetic.invalid/owned1970"}`)
			}))
			defer server.Close()
			client := New(context.Background(), nil, discoveryFixture(server.URL), "")
			defer client.Close()
			if mode == "missing" {
				client.proxy.binary = filepath.Join(t.TempDir(), "missing")
			} else {
				pool, _ := proxyTestPool(t, mode)
				client.proxy = pool
			}
			endpoint, err := client.RepositoryEndpoint(context.Background(), domain.FutoBackendConfiguration{Type: "yucca", AccessToken: json.RawMessage(`"token1970"`)}, "owned1970")
			if err != nil || endpoint != "rest:http://synthetic.invalid/owned1970" || calls != 1 {
				t.Fatal("direct fallback failed")
			}
		})
	}
}
