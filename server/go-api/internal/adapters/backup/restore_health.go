package backup

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// checkRestoredAPI 启动同一 Go 二进制的独立普通 API，仅监听原健康检查回环端口；不启动 Node 或代理外部服务。
// parent 取消或 180s 到期终止子进程，所有路径等待其真实退出；仅 ping 成功才允许维护恢复成功结束。
func checkRestoredAPI(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 180*time.Second)
	defer cancel()
	binary, e := os.Executable()
	if e != nil {
		return e
	}
	command := exec.CommandContext(ctx, binary, "--restore-health-check")
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
	command.WaitDelay = 10 * time.Second
	if e = command.Start(); e != nil {
		return e
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	exited := false
	defer func() {
		cancel()
		if !exited {
			<-done
		}
	}()
	client := http.Client{Timeout: 5 * time.Second}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return errors.New("Server health check failed, took too long to start.")
		case <-done:
			exited = true
			return errors.New("Server health check failed, server exited before readiness")
		case <-ticker.C:
			request, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:33001/api/server/ping", nil)
			if e != nil {
				return e
			}
			response, e := client.Do(request)
			if e == nil {
				response.Body.Close()
				if response.StatusCode == 200 {
					return nil
				}
			}
		}
	}
}
