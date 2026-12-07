package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// FutoIntegrations 使用原数据库与系统配置链路，避免第二套数据库备份设置。
type FutoIntegrations struct {
	repositories *FutoRepositories
	backends     *FutoBackends
	restic       ports.FutoResticAvailability
	features     ports.FutoCloudFeatures
	store        ports.FutoIntegrationStore
	libraries    ports.LibraryStore
	info         *ServerInfo
	mediaPath    string
	schedules    *FutoSchedules
	events       ports.FutoIntegrationEvents
	// maintenance 装配没有 Immich 集成模块；只读取已有配置，不同步媒体选择。
	maintenance bool
}

// NewFutoIntegrations 注入当前媒体根目录和实际依赖；不做文件或数据库初始化。
func NewFutoIntegrations(store ports.FutoIntegrationStore, libraries ports.LibraryStore, info *ServerInfo, mediaPath string, repositories *FutoRepositories, backends *FutoBackends, restic ports.FutoResticAvailability, features ports.FutoCloudFeatures) *FutoIntegrations {
	return &FutoIntegrations{store: store, libraries: libraries, info: info, mediaPath: mediaPath, repositories: repositories, backends: backends, restic: restic, features: features}
}

// Get 在 ctx 下读取最新有效库与原集成行；保留 StorageFolder 枚举顺序和原配置 JSON。
func (s *FutoIntegrations) Get(ctx context.Context) (domain.FutoIntegrationsConfig, error) {
	if s.maintenance {
		row, e := s.store.FutoImmichIntegration(ctx)
		return domain.FutoIntegrationsConfig{ImmichIntegration: row}, e
	}
	rows, e := s.libraries.Libraries(ctx)
	if e != nil {
		return domain.FutoIntegrationsConfig{}, e
	}
	value := domain.FutoIntegrationsConfig{ImmichState: &domain.FutoImmichState{DataPath: s.mediaPath, DataFolders: []string{"encoded-video", "library", "upload", "profile", "thumbs", "backups"}, Libraries: []domain.FutoImmichLibrary{}}}
	for _, r := range rows {
		value.ImmichState.Libraries = append(value.ImmichState.Libraries, domain.FutoImmichLibrary{ID: r.ID, Name: r.Name, ImportPaths: r.ImportPaths, ExclusionPatterns: r.ExclusionPatterns})
	}
	value.ImmichIntegration, e = s.store.FutoImmichIntegration(ctx)
	return value, e
}

// IgnoreWarning 在 ctx 下保存原警告标志；不改变数据库备份启停或已有任务。
func (s *FutoIntegrations) IgnoreWarning(ctx context.Context) error {
	return s.store.IgnoreFutoDatabaseDumpWarning(ctx)
}

// ConfigureDatabaseDump 在 ctx 下合并两个可选字段，再走完整验证、持久化和 worker 通知。
// 即使空 patch 也执行原完整配置用例，不绕过配置文件只读模式或其他配置校验。
func (s *FutoIntegrations) ConfigureDatabaseDump(ctx context.Context, patch domain.FutoDatabaseDumpUpdate) error {
	if s.maintenance {
		return fault(domain.Invalid, "Immich integration is not enabled.")
	}
	config, e := s.info.Configuration(ctx, "admin", false)
	if e != nil {
		return e
	}
	database := config["backup"].(map[string]any)["database"].(map[string]any)
	if patch.Enabled != nil {
		database["enabled"] = *patch.Enabled
	}
	if patch.KeepLastAmount != nil {
		database["keepLastAmount"] = *patch.KeepLastAmount
	}
	_, e = s.info.UpdateConfiguration(ctx, config)
	return e
}

// UseMaintenanceProfile 在 HTTP/时钟启动前选择原维护模块配置，运行中不能切换。
func (s *FutoIntegrations) UseMaintenanceProfile() { s.maintenance = true }
