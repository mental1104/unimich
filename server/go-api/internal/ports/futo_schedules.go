package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// FutoScheduleStore 读取原计划与安装身份；身份只在原键缺失时创建，绝不覆盖已有值。
type FutoScheduleStore interface {
	// FutoSchedules 在 ctx 下读取原无排序计划行及按 ordering 排列的仓库数组。
	FutoSchedules(context.Context) ([]domain.FutoScheduleStatus, error)
	// FutoScheduleIdentity 在 ctx 下执行原 insert-on-conflict，再返回原 JSON，不读取加密密钥。
	FutoScheduleIdentity(context.Context) (json.RawMessage, error)
	// FutoScheduleStatus 读取原公开计划及有序关联，缺失返回 nil。
	FutoScheduleStatus(context.Context, string) (*domain.FutoScheduleStatus, error)
	// FutoImmichIntegration 读取受集成管理的计划引用，缺失返回 nil。
	FutoImmichIntegration(context.Context) (*domain.FutoImmichIntegration, error)
	// CreateFutoSchedule 保存原行，关联由后续独立操作插入，保留原非原子失败边界。
	CreateFutoSchedule(context.Context, string, domain.FutoSchedulePatch) error
	// PatchFutoSchedule 仅更新存在字段，返回行数不改变原缺失计划的后续处理顺序。
	PatchFutoSchedule(context.Context, string, domain.FutoSchedulePatch) error
	// FutoScheduleRepositories 返回原关联集合，供按先加后删的顺序计算差分。
	FutoScheduleRepositories(context.Context, string) ([]string, error)
	// LinkFutoSchedule/UnlinkFutoSchedule 逐项修改原关联，不吞掉重复或外键错误。
	LinkFutoSchedule(context.Context, string, string) error
	UnlinkFutoSchedule(context.Context, string, string) error
	// DeleteFutoSchedule 精确删除原行，级联由原迁移负责。
	DeleteFutoSchedule(context.Context, string) error
	// MarkFutoScheduleRun 在 ctx 下分别记录真实启动或完成时间，不伪造备份成功。
	MarkFutoScheduleRun(context.Context, string, time.Time, bool) error
	// ActiveFutoBackupRepositories 查询真实 queued/running 备份，用于原入队去重。
	ActiveFutoBackupRepositories(context.Context) ([]string, error)
	// QueueFutoScheduleBackups 一次写入多个原任务，返回实际公开任务；不以此宣称任务完成。
	QueueFutoScheduleBackups(context.Context, []string) ([]domain.FutoJobStatus, error)
	// ActiveFutoScheduleJobs 返回指定任务中仍活动的数量，缺失/终态按原 allSettled 可结束等待。
	ActiveFutoScheduleJobs(context.Context, []string) (int64, error)
	// FutoRepository/FutoBackend 只为原 skipped 指标读取真实远端身份和后端配置。
	FutoRepository(context.Context, string) (*domain.FutoRepositoryRecord, error)
	FutoBackend(context.Context, string) (*domain.FutoBackendRecord, error)
}

// FutoScheduleEvents 按原零参数 JSON 事件名广播实际持久化结果。
type FutoScheduleEvents interface {
	// JobQueued 在实际入队后广播原 JobCreate，不包含 data/log/sequence。
	JobQueued(context.Context, domain.FutoJobStatus) error
	ScheduleEvent(context.Context, string, string, json.RawMessage) error
}

// FutoScheduleTelemetry 保留原结构化 opt-in 日志与独立云备份指标，后者不要求遥测同意键。
type FutoScheduleTelemetry interface {
	FutoOnboardingTelemetry
	BackupSkipped(domain.FutoBackendConfiguration, string)
}
