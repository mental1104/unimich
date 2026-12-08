package httpapi

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http/httptest"
	"strings"
	"testing"
)

// backupSyncHTTPStub 记录命令是否经过DTO校验，不接触真实Redis。
type backupSyncHTTPStub struct{ calls int }

// BackupSyncLease 对通过的命令返回冲突，验证HTTP200与held=false并不代表上传许可。
func (s *backupSyncHTTPStub) BackupSyncLease(_ context.Context, _, _, _ string) (bool, error) {
	s.calls++
	return false, nil
}

// TestBackupSyncBody 拒绝额外账号/未知字段、串联JSON及超限正文，并验证冲突响应不泄漏持有者能力。
func TestBackupSyncBody(t *testing.T) {
	stub := &backupSyncHTTPStub{}
	server := &Server{backupSync: application.NewBackupSync(stub)}
	token := domain.NewFutoUUID()
	valid := `{"token":"` + token + `","action":"acquire"}`
	actor := domain.Actor{User: domain.User{ID: domain.NewFutoUUID()}}
	for _, body := range []string{valid + `{}`, `{"token":"` + token + `","action":"acquire","userId":"other"}`, valid + strings.Repeat(" ", 1024)} {
		if e := server.backupSyncLease(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/fork/backup-sync/lease", strings.NewReader(body)), actor); e == nil || stub.calls != 0 {
			t.Fatal("invalid body reached store")
		}
	}
	w := httptest.NewRecorder()
	if e := server.backupSyncLease(w, httptest.NewRequest("POST", "/api/fork/backup-sync/lease", strings.NewReader(valid)), actor); e != nil {
		t.Fatal(e)
	}
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "{\"held\":false,\"ttlSeconds\":180}" || w.Header().Get("Cache-Control") != "private, no-store" || stub.calls != 1 {
		t.Fatal("unexpected lease conflict reply", w.Body.String())
	}
}
