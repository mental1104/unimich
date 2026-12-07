package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"sync"
)

// Status 在 ctx 下聚合实际工具、仓库/后端、计划/任务与主配置；未登记时只返回真实工具可用性。
// 已受理请求遵循原脱离 HTTP 断连的生命周期；字段投影保留原 null/缺失规则。
func (s *FutoIntegrations) Status(ctx context.Context) (domain.FutoIntegrationStatus, error) {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	integration, e := s.store.FutoImmichIntegration(ctx)
	if e != nil {
		return domain.FutoIntegrationStatus{}, e
	}
	result := domain.FutoIntegrationStatus{ResticAvailable: s.restic.Available(ctx)}
	if integration == nil || s.maintenance {
		return result, nil
	}
	result.Integration = integration
	var repositories []json.RawMessage
	var backends []domain.FutoBackend
	var ignored, enabled bool
	errs := make([]error, 7)
	var wait sync.WaitGroup
	// 各项只写自己的输出，在所有读取完成后组装；原云功能读取异常回落 false。
	wait.Add(7)
	go func() { defer wait.Done(); repositories, errs[0] = s.repositories.List(ctx) }()
	go func() { defer wait.Done(); backends, errs[1] = s.backends.List(ctx) }()
	go func() {
		defer wait.Done()
		result.Schedule, errs[2] = s.store.FutoScheduleStatus(ctx, integration.ScheduleID)
	}()
	go func() {
		defer wait.Done()
		result.LatestBackupJob, errs[3] = s.store.FutoBackupJobStatus(ctx, integration.ID)
	}()
	go func() {
		defer wait.Done()
		config, e := s.info.Configuration(ctx, "admin", false)
		if e != nil {
			errs[4] = e
			return
		}
		backup, ok := config["backup"].(map[string]any)
		if !ok {
			errs[4] = errors.New("backup configuration invalid")
			return
		}
		database, ok := backup["database"].(map[string]any)
		if !ok {
			errs[4] = errors.New("backup configuration invalid")
			return
		}
		raw, e := json.Marshal(database)
		if e != nil {
			errs[4] = e
			return
		}
		value := &domain.FutoDumpStatus{}
		if e = json.Unmarshal(raw, value); e != nil {
			errs[4] = e
			return
		}
		result.DatabaseDump = value
	}()
	go func() { defer wait.Done(); ignored, errs[5] = s.store.FutoDumpWarningIgnored(ctx) }()
	go func() { defer wait.Done(); enabled = s.features.CloudFeature(ctx, "immich-database-dump-alert") }()
	wait.Wait()
	for _, e := range errs {
		if e != nil {
			return domain.FutoIntegrationStatus{}, e
		}
	}
	result.WarningIgnored = &ignored
	result.WarningEnabled = &enabled
	backendID := ""
	for _, raw := range repositories {
		var row struct {
			ID       string `json:"id"`
			Backends struct {
				Primary struct {
					ID string `json:"id"`
				} `json:"primary"`
			} `json:"backends"`
		}
		if e = json.Unmarshal(raw, &row); e != nil {
			return domain.FutoIntegrationStatus{}, e
		}
		if row.ID == integration.ID {
			result.Repository = raw
			backendID = row.Backends.Primary.ID
			break
		}
	}
	for i := range backends {
		if backends[i].ID == backendID {
			result.Backend = &backends[i]
			break
		}
	}
	return result, nil
}
