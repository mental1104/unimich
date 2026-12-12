package socketio

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"log/slog"
	"time"
)

type mobileChangeReader func(context.Context, string) ([]domain.MobileChange, string, error)

// WatchMobileChanges 每个 API 进程只运行一个读取器；无在线移动端时不查询图库。
// 同一轮分页固定回看边界，下一轮重读最近五秒并按版本去重，补偿并发事务的提交顺序。
func (s *Server) WatchMobileChanges(read mobileChangeReader) {
	s.mobileDone = make(chan struct{})
	go func() {
		defer close(s.mobileDone)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		cursor := ""
		seen := map[string]bool{}
		floor := ""
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
			}
			if len(s.mobile.list(time.Now())) == 0 {
				cursor = ""
				floor = ""
				clear(seen)
				continue
			}
			for page := 0; page < 8; page++ {
				ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
				changes, lower, err := read(ctx, cursor)
				cancel()
				if err != nil {
					if s.ctx.Err() == nil {
						slog.Warn("Mobile asset change read failed")
					}
					break
				}
				if floor == "" {
					floor = lower
				}
				for _, c := range changes {
					cursor = c.Revision
					if !seen[c.Revision] {
						s.mobile.notify(c)
						seen[c.Revision] = true
					}
				}
				if len(changes) == 256 {
					continue
				}
				cursor = floor
				for rev := range seen {
					if rev < floor {
						delete(seen, rev)
					}
				}
				floor = ""
				break
			}
		}
	}()
}

func (r *mobileRegistry) notify(c domain.MobileChange) {
	r.mu.Lock()
	var send []func(domain.MobileChange)
	for _, conn := range r.sessions {
		if conn.owner == c.Owner && time.Since(conn.LastSeen) < mobileTTL && conn.send != nil {
			send = append(send, conn.send)
		}
	}
	r.mu.Unlock()
	for _, emit := range send {
		emit(c)
	}
}
