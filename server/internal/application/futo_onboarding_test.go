package application

import (
	"context"
	"testing"
	"time"
)

// TestFutoOnboardingOperationLifetime 核验已受理配置操作忽略 HTTP 取消，但进程关闭可终止等待；不使用真实配置或密钥。
func TestFutoOnboardingOperationLifetime(t *testing.T) {
	parent, closeProcess := context.WithCancel(context.Background())
	defer closeProcess()
	request, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	service := NewFutoOnboarding(parent, nil, nil, nil, nil, nil)
	operation, release := service.operationContext(request)
	defer release()
	disconnect()
	if operation.Err() != nil {
		t.Fatal("accepted operation canceled by HTTP disconnect")
	}
	closeProcess()
	select {
	case <-operation.Done():
	case <-time.After(time.Second):
		t.Fatal("operation did not stop with process")
	}
	// 已关闭进程也不能受理新的后台配置操作，避免 AfterFunc 调度窗口留下可写请求。
	next, releaseNext := service.operationContext(context.Background())
	defer releaseNext()
	if next.Err() == nil {
		t.Fatal("operation accepted after process shutdown")
	}
}
