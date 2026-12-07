package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"runtime/debug"
	"sync"
)

// FutoBootstrap 发布本代实际初始化结果；重建期间保持上一状态，失败后成功不清除内部旧错误，与原仓库一致。
type FutoBootstrap struct {
	mutex      sync.RWMutex
	status     string
	errorText  string
	errorStack string
}

// NewFutoBootstrap 创建尚未初始化的状态；构造本身不执行迁移或声明 ready。
func NewFutoBootstrap() *FutoBootstrap { return &FutoBootstrap{status: "not-ready"} }

// Run 在 ctx 下执行真实初始化 action，记录最终状态；原 bootstrap 吞掉错误，调用者须通过 Snapshot 观察失败。
// action 不得记录密钥，且由进程装配保证不存在并发 bootstrap。
func (s *FutoBootstrap) Run(ctx context.Context, action func(context.Context) error) {
	e := action(ctx)
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if e != nil {
		s.status, s.errorText = "error", e.Error()
		s.errorStack = string(debug.Stack())
		return
	}
	s.status = "ready"
}

// ErrorReport 返回受锁保护的本代真实错误副本；尚未失败时为 nil，成功重建后仍保留原历史错误语义。
func (s *FutoBootstrap) ErrorReport() *domain.FutoBootstrapError {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	if s.errorText == "" {
		return nil
	}
	return &domain.FutoBootstrapError{Type: "Error", Message: s.errorText, Stack: s.errorStack}
}

// Snapshot 返回互相一致的状态与错误副本；ready 响应层必须省略保留的历史错误。
func (s *FutoBootstrap) Snapshot() (string, string) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.status, s.errorText
}
