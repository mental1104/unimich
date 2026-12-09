package application

import (
	"errors"
	"testing"
)

// failingSupportWriter 模拟真实异步写流失败，不能将丢弃当作成功写入。
type failingSupportWriter struct{}

// Write 对每条实际提交数据返回文件错误，不拥有或记录任何原日志。
func (failingSupportWriter) Write(data []byte) (int, error) {
	return 0, errors.New("synthetic write failure")
}

// Close 对无资源的合成 writer 幂等成功。
func (failingSupportWriter) Close() error { return nil }

// TestSupportLocalFailureCountsAllLines 验证本地文件失败不会阻塞业务收尾，所有提交行均被明确计入丢弃。
func TestSupportLocalFailureCountsAllLines(t *testing.T) {
	s := newFutoSupportSession(failingSupportWriter{}, nil)
	for i := 0; i < 100; i++ {
		s.Record("backup", "stdout", "synthetic1970")
	}
	out := s.finish()
	if out.LocalDroppedLines != 100 || out.DroppedLines != 0 || out.SessionID != "" {
		t.Fatal("Local failure drop accounting changed")
	}
}
