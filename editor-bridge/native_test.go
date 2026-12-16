package main

import (
	"net/http"
	"testing"
	"time"
)

func TestMissingNativeWindowDoesNotLaunchBrowser(t *testing.T) {
	// go test 的临时目录没有窗口程序，缺失时绝不能静默退回浏览器。
	returned := make(chan struct{})
	err := launchPicker("http://127.0.0.1:1/session/", false, &http.Server{}, func() error { close(returned); return http.ErrServerClosed })
	if err == nil {
		t.Fatal("expected a missing native picker error")
	}
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("listener not started")
	}
}
