package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// 用匿名管道交付仅限本次会话的地址，避免进入进程参数、浏览历史和日志。
func runNative(server *http.Server, endpoint string, done <-chan error) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(exe), "Unimich Picker.app", "Contents", "MacOS", "Picker")
	cmd := exec.Command(path, "--session")
	if runtime.GOOS == "windows" {
		script := filepath.Join(filepath.Dir(exe), "Picker.ps1")
		if _, err := os.Stat(script); err != nil {
			return err
		}
		cmd = exec.Command("powershell.exe", "-NoProfile", "-STA", "-File", script, "-Session")
	}
	cmd.Stdin = strings.NewReader(endpoint + "\n")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start native picker (rebuild editor-bridge): %w", err)
	}
	defer server.Close()
	exit := make(chan error, 1)
	go func() { exit <- cmd.Wait() }()
	select {
	case err := <-exit:
		return err
	case err := <-done:
		_ = cmd.Process.Kill()
		<-exit
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

func launchPicker(endpoint string, browser bool, server *http.Server, serve func() error) error {
	if browser {
		if err := exec.Command("open", endpoint).Run(); err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, "Picker active on this Mac. Press Ctrl+C to stop.")
		return serve()
	}
	done := make(chan error, 1)
	go func() { done <- serve() }()
	return runNative(server, endpoint, done)
}
