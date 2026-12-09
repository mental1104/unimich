package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerJobReferenceEvents 是原iPhone协调器的JobSuccess入口；自行处理准入失败，不以空实现代替监听者。
type WorkerJobReferenceEvents interface {
	WorkerJobSucceeded(context.Context, QueuedJob, domain.WorkerJobOutcome) error
}

// WorkerJobErrorEvents 执行原NotificationService错误监听者；管理员/通知SQL失败必须返回，不能继续计指标。
type WorkerJobErrorEvents interface {
	WorkerNotifyJobError(context.Context, QueuedJob, error) error
}

// WorkerJobAdministrator 沿原完整管理员查询返回首个ID；不存在返回nil，ctx取消与查询错误传播。
type WorkerJobAdministrator interface {
	WorkerJobAdminID(context.Context) (*string, error)
}
