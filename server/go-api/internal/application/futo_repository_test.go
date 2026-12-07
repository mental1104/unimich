package application

import (
	"context"
	"testing"
	"time"
)

// TestRepositoryOperationCancellation 固定已受理操作的原断连语义和明确的进程关闭边界。
func TestRepositoryOperationCancellation(t *testing.T) {
	parent, closeProcess := context.WithCancel(context.Background())
	defer closeProcess()
	request, disconnect := context.WithCancel(context.Background())
	service := &FutoRepositories{parent: parent}
	operation, release := service.operationContext(request)
	defer release()
	disconnect()
	if operation.Err() != nil {
		t.Fatal("Accepted operation was cancelled by HTTP disconnect")
	}
	closeProcess()
	select {
	case <-operation.Done():
	case <-time.After(time.Second):
		t.Fatal("Process shutdown did not cancel accepted operation")
	}
}

// TestFutoEncryptionPassword 固定冻结 Node 24.22.1 的空值、无效尾部、奇数字符和正常 32 字节向量。
func TestFutoEncryptionPassword(t *testing.T) {
	if got, e := futoEncryptionPassword("", "synthetic1970"); e != nil || got != "bc56e9083e069c7228477f933a66ef8e163d758018c8b33f0e7f842b64632e1f" {
		t.Fatal("Frozen HKDF fixture mismatch")
	}
	if got, e := futoEncryptionPassword("1a7", "synthetic1970"); e != nil || got != "321e86f41a78e032e74df6d94612b62864a4ae905228b2f2cdb64f923b7f64f3" {
		t.Fatal("Frozen HKDF fixture mismatch")
	}
	if got, e := futoEncryptionPassword("gg", "synthetic1970"); e != nil || got != "bc56e9083e069c7228477f933a66ef8e163d758018c8b33f0e7f842b64632e1f" {
		t.Fatal("Frozen HKDF fixture mismatch")
	}
	if got, e := futoEncryptionPassword("0000000000000000000000000000000000000000000000000000000000000000", "synthetic1970"); e != nil || got != "fbab877c18e60f624cf9fc0c3c25aeb3cbb10dd8d582dbc32eed3e8d04b88dd3" {
		t.Fatal("Frozen HKDF fixture mismatch")
	}
}
