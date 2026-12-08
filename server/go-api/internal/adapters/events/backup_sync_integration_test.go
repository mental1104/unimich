package events

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestBackupSyncLeaseAtomicity 仅连接显式隔离Redis，验证多设备竞争、账号隔离、过期及旧持有者释放。
// 每轮只清理自己的随机测试key，不清空队列或数据库。
func TestBackupSyncLeaseAtomicity(t *testing.T) {
	addr := os.Getenv("UNIMICH_BACKUP_SYNC_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("owned sync lease Redis not configured")
	}
	if os.Getenv("UNIMICH_BACKUP_SYNC_TEST_PROJECT") != "remmich-sync-lock-20261208" {
		t.Fatal("owned project required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bus, err := NewConfigBus(addr, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	user, other := domain.NewFutoUUID(), domain.NewFutoUUID()
	defer bus.client.Del(context.Background(), "unimich:backup-sync:v1:"+user, "unimich:backup-sync:v1:"+other)
	var wg sync.WaitGroup
	winners := make(chan string, 32)
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			token := domain.NewFutoUUID()
			held, e := bus.BackupSyncLease(ctx, user, token, "acquire")
			if e != nil {
				t.Error(e)
			}
			if held {
				winners <- token
			}
		}()
	}
	wg.Wait()
	close(winners)
	if len(winners) != 1 {
		t.Fatalf("expected one holder, got %d", len(winners))
	}
	token := <-winners
	for _, action := range []string{"acquire", "renew"} {
		if held, e := bus.BackupSyncLease(ctx, user, token, action); e != nil || !held {
			t.Fatal("holder lost lease", e)
		}
	}
	stranger := domain.NewFutoUUID()
	for _, action := range []string{"renew", "release", "acquire"} {
		if held, e := bus.BackupSyncLease(ctx, user, stranger, action); e != nil || held {
			t.Fatal("stranger changed lease", e)
		}
	}
	if held, e := bus.BackupSyncLease(ctx, other, stranger, "acquire"); e != nil || !held {
		t.Fatal("account isolation failed", e)
	}
	if e := bus.client.PExpire(ctx, "unimich:backup-sync:v1:"+user, time.Millisecond).Err(); e != nil {
		t.Fatal(e)
	}
	time.Sleep(5 * time.Millisecond)
	if held, e := bus.BackupSyncLease(ctx, user, token, "renew"); e != nil || held {
		t.Fatal("expired lease revived", e)
	}
	if held, e := bus.BackupSyncLease(ctx, user, stranger, "acquire"); e != nil || !held {
		t.Fatal("takeover failed", e)
	}
	if held, e := bus.BackupSyncLease(ctx, user, token, "release"); e != nil || held {
		t.Fatal("old holder released new lease", e)
	}
	if held, e := bus.BackupSyncLease(ctx, user, stranger, "release"); e != nil || !held {
		t.Fatal("release failed", e)
	}
}
