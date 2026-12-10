package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
	"time"
)

// selectionStore 用互不相同的错误标记原备份路径；嵌入端口禁止测试悄悄调用未预期业务。
type selectionStore struct {
	ports.MediaStore
	backup error
}

// BackupUploadGate 对合成 userID 不设置其他暂停条件；ctx 不产生外部查询。
func (s selectionStore) BackupUploadGate(ctx context.Context, userID string) (domain.BackupUploadGate, error) {
	return domain.BackupUploadGate{}, nil
}

// BackupUploadTarget 用 ctx/userID 触达原备份分支时返回专用错误，不实际写文件。
func (s selectionStore) BackupUploadTarget(ctx context.Context, userID string) (*domain.BackupUploadTarget, error) {
	return nil, s.backup
}

// selectionFiles 标记进入普通内容上传后的文件入口，不写合成 input。
type selectionFiles struct {
	ports.UploadFiles
	ordinary error
}

// SetTimes 在 ctx/file/modified 下返回专用错误，证明调用方选中了普通上传分支。
func (s selectionFiles) SetTimes(ctx context.Context, file domain.StagedMedia, modified time.Time) error {
	return s.ordinary
}

// selectionGate 模拟有类型的临时门禁，同时提供 true 的旧无类型能力以验证优先级。
type selectionGate struct{ ports.ContentUploadGate }

// Ready 为 ctx 返回旧无类型 true；测试要求 ReadyFor 优先，不能让此值误选视频路径。
func (selectionGate) Ready(ctx context.Context) (bool, error) { return true, nil }

// ReadyFor 仅选择 input.Type 为 IMAGE 的请求；ctx 不访问外部依赖。
func (selectionGate) ReadyFor(ctx context.Context, input domain.StagedMedia) (bool, error) {
	return input.Type == "IMAGE", nil
}

// TestMediaContentSelection 保证照片走内容路径、视频继续查询原备份目标，不因门禁存在而改变路由。
func TestMediaContentSelection(t *testing.T) {
	backup, ordinary := errors.New("backup selected"), errors.New("ordinary selected")
	service := NewMedia(selectionStore{backup: backup}, selectionFiles{ordinary: ordinary}, nil, nil, nil)
	service.UseContentGate(selectionGate{})
	for _, kind := range []string{"IMAGE", "VIDEO"} {
		_, _, err := service.Upload(context.Background(), domain.Actor{}, domain.MediaCreate{File: domain.StagedMedia{Type: kind}})
		expected := backup
		if kind == "IMAGE" {
			expected = ordinary
		}
		if !errors.Is(err, expected) {
			t.Fatal("Media-specific content routing changed")
		}
	}
}
