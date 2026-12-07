package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TimelineStore 只读真实资产分桶，ctx 取消向数据库传播；结果 JSON 仅为原预序列化 HTTP 边界。
type TimelineStore interface {
	// PartnerExists 检查 byID -> withID 原关系，activeOnly 控制软删除用户过滤。
	PartnerExists(ctx context.Context, byID, withID string, activeOnly bool) (bool, error)
	// Partners 返回 userID 的有效 outgoing 方向伙伴，用于原时间线扩展。
	Partners(ctx context.Context, userID string, outgoing bool) ([]domain.Partner, error)
	// TimelineBuckets 按 actor/query 读取月计数，不伪造无 EXIF 资源的桶内容。
	TimelineBuckets(ctx context.Context, actor domain.Actor, query domain.TimelineQuery) ([]domain.TimelineBucketCount, error)
	// TimelineBucket 按 actor/query/bucket 读取原平行数组 JSON，日期和数值由 PostgreSQL 原类型编码。
	TimelineBucket(ctx context.Context, actor domain.Actor, query domain.TimelineQuery, bucket string) ([]byte, error)
}
