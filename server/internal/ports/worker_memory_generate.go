package ports

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerMemoryYear 是同一 UTC 日历日的往年资产；顺序沿用数据库，不按 ID 重新排序。
type WorkerMemoryYear struct {
	Year     int
	AssetIDs []string
}

// WorkerMemoryBirthday 保存原人物组、非空姓名及出生日期；BirthDate 是 UTC 日历日期而非本地时刻。
type WorkerMemoryBirthday struct {
	GroupID, Name string
	BirthDate     time.Time
}

// WorkerMemoryGenerationStore 是记忆生成用例的持久化边界；每个记忆独立事务，进度另行提交。
// 所有方法接受 ctx 取消；777 会话锁包围回调，用户快照在锁外读取。
type WorkerMemoryGenerationStore interface {
	WorkerMemoryOwners(ctx context.Context) ([]string, error)
	WithWorkerMemoryGenerationLock(ctx context.Context, callback func() error) error
	ReadWorkerMemoryState(ctx context.Context) (json.RawMessage, error)
	SaveWorkerMemoryState(ctx context.Context, state json.RawMessage) error
	WorkerOnThisDayAssets(ctx context.Context, ownerID string, target time.Time) ([]WorkerMemoryYear, error)
	WorkerBirthdayPeople(ctx context.Context, ownerID string, target time.Time) ([]WorkerMemoryBirthday, error)
	WorkerBirthdayYears(ctx context.Context, ownerID, groupID string, birthDate, until time.Time) ([]int, error)
	WorkerBirthdayAssets(ctx context.Context, ownerID, groupID string, date time.Time, limit int) ([]string, error)
	CreateWorkerMemory(ctx context.Context, ownerID string, input domain.MemoryCreate) error
}
