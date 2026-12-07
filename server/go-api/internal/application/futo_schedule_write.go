package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// scheduleContext 将已受理计划操作与 HTTP 断连分离，仍响应进程 parent；调用者必须 defer release。
func (s *FutoSchedules) scheduleContext(request context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(request))
	stop := context.AfterFunc(s.parent, cancel)
	if s.parent.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

// emit 在 ctx 下沿用原事件字段顺序，schedule 为完整计划或 lastRun/lastFinished 差分，删除时为 nil。
func (s *FutoSchedules) emit(ctx context.Context, kind, id string, schedule any) error {
	var raw json.RawMessage
	if schedule != nil {
		var e error
		raw, e = domain.FutoJSON(schedule)
		if e != nil {
			return e
		}
	}
	return s.events.ScheduleEvent(ctx, kind, id, raw)
}

// Create 在 ctx 下按原顺序写行/逐项关联、遥测和事件，再注册真实定时器；失败不回滚原已写登记。
func (s *FutoSchedules) Create(ctx context.Context, p domain.FutoSchedulePatch) (*domain.FutoScheduleStatus, error) {
	ctx, release := s.scheduleContext(ctx)
	defer release()
	id := domain.NewFutoUUID()
	if e := s.store.CreateFutoSchedule(ctx, id, p); e != nil {
		return nil, e
	}
	for _, repository := range *p.Repositories {
		if e := s.store.LinkFutoSchedule(ctx, id, repository); e != nil {
			return nil, e
		}
	}
	row, e := s.store.FutoScheduleStatus(ctx, id)
	if e != nil {
		return nil, e
	}
	if row == nil {
		return nil, &domain.Fault{Kind: domain.Missing, Message: "Schedule not found"}
	}
	s.telemetry.RepositoryTelemetry(fmt.Sprintf("Created schedule for %d repositories", len(*p.Repositories)), map[string]any{"scheduleId": id, "repositories": *p.Repositories})
	if e = s.emit(ctx, "ScheduleCreate", id, row); e != nil {
		return nil, e
	}
	if e = s.register(ctx, *row, false); e != nil {
		return nil, e
	}
	return row, nil
}

// Update 在 ctx 下限制集成管理的计划仅可单独修改 paused，关联按原先加后删再改 ordering。
func (s *FutoSchedules) Update(ctx context.Context, id string, p domain.FutoSchedulePatch) (*domain.FutoScheduleStatus, error) {
	ctx, release := s.scheduleContext(ctx)
	defer release()
	integration, e := s.store.FutoImmichIntegration(ctx)
	if e != nil {
		return nil, e
	}
	onlyPaused := p.Paused != nil && p.Name == nil && p.Cron == nil && p.Repositories == nil
	if integration != nil && integration.ScheduleID == id && !onlyPaused {
		return nil, &domain.Fault{Kind: domain.Invalid, Message: "Schedule managed by Immich integration"}
	}
	return s.Apply(ctx, id, p)
}

// Apply 在 ctx 下应用原内部计划更新，不经过公开接口的集成管理门禁；仅集成编排和已校验的 Update 调用。
// 保留逐项关联、持久化、事件、最后注册 cron 的顺序，非法 cron 不回滚前面的真实写入。
func (s *FutoSchedules) Apply(ctx context.Context, id string, p domain.FutoSchedulePatch) (*domain.FutoScheduleStatus, error) {
	ctx, release := s.scheduleContext(ctx)
	defer release()
	linked, e := s.store.FutoScheduleRepositories(ctx, id)
	if e != nil {
		return nil, e
	}
	if p.Repositories != nil {
		existing := map[string]bool{}
		for _, v := range linked {
			existing[v] = true
		}
		incoming := map[string]bool{}
		for _, v := range *p.Repositories {
			incoming[v] = true
			if !existing[v] {
				if e = s.store.LinkFutoSchedule(ctx, id, v); e != nil {
					return nil, e
				}
			}
		}
		for _, v := range linked {
			if !incoming[v] {
				if e = s.store.UnlinkFutoSchedule(ctx, id, v); e != nil {
					return nil, e
				}
			}
		}
	}
	if e = s.store.PatchFutoSchedule(ctx, id, p); e != nil {
		return nil, e
	}
	row, e := s.store.FutoScheduleStatus(ctx, id)
	if e != nil {
		return nil, e
	}
	if row == nil {
		return nil, &domain.Fault{Kind: domain.Missing, Message: "Schedule not found"}
	}
	s.telemetry.RepositoryTelemetry("Updated schedule", map[string]any{"scheduleId": id})
	if e = s.emit(ctx, "ScheduleUpdate", id, row); e != nil {
		return nil, e
	}
	if e = s.register(ctx, *row, true); e != nil {
		return nil, e
	}
	return row, nil
}

// Delete 在 ctx 下先删除持久化行再删除原运行登记；缺失运行登记保留原 500，不静默伪装成功。
func (s *FutoSchedules) Delete(ctx context.Context, id string) error {
	ctx, release := s.scheduleContext(ctx)
	defer release()
	integration, e := s.store.FutoImmichIntegration(ctx)
	if e != nil {
		return e
	}
	if integration != nil && integration.ScheduleID == id {
		return &domain.Fault{Kind: domain.Invalid, Message: "Schedule managed by Immich integration"}
	}
	if e = s.store.DeleteFutoSchedule(ctx, id); e != nil {
		return e
	}
	s.mutex.Lock()
	_, exists := s.entries[id]
	if exists {
		delete(s.entries, id)
	}
	s.mutex.Unlock()
	if !exists {
		return errors.New("backup cron job not found")
	}
	s.telemetry.RepositoryTelemetry("Deleted schedule", map[string]any{"scheduleId": id})
	return s.emit(ctx, "ScheduleDelete", id, nil)
}
