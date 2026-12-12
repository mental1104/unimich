package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// StackEvents 在成功写入堆叠后通知本人客户端重新读取，不携带成员或私有路径。
type StackEvents interface {
	// StacksChanged 在 ctx 下向 userID 房间发送原无参数 on_asset_stack_update，返回投递错误。
	StacksChanged(ctx context.Context, userID string) error
}

// StackStore 使用原表与 FK 维护堆叠；ctx 取消须停止查询和未提交事务，不删除媒体文件。
type StackStore interface {
	PreviewPhotoPairs(ctx context.Context, owner string, offset int) (domain.PhotoPairPreview, error)
	ConfirmPhotoPair(ctx context.Context, owner, first, second string) (string, error)
	// OwnedStackIDs 返回 userID 拥有的 ids 子集，保持原 UUID 字符串比较由应用完成。
	OwnedStackIDs(ctx context.Context, userID string, ids []string) ([]string, error)
	// SearchStacks 返回 userID 的堆叠；primary 非 nil 时按主资产过滤，成员按原可见性及拍摄时间加载。
	SearchStacks(ctx context.Context, userID string, primary *string) ([]domain.StackView, error)
	// Stack 返回 id 详情，tags 控制嵌套标签是否加载；无记录返回 ErrNotFound。
	Stack(ctx context.Context, id string, tags bool) (domain.StackView, error)
	// CreateStack 在同一事务合并 userID 请求 ids 中的原主图堆叠，首项作主图，返回创建时 DTO 模型。
	CreateStack(ctx context.Context, userID string, ids []string) (domain.StackView, error)
	// UpdateStack 保存 id 和可选 primary，并返回含 tags 的详情；nil 仍执行原无字段更新。
	UpdateStack(ctx context.Context, id string, primary *string) (domain.StackView, error)
	// DeleteStacks 删除 ids，仅由原 FK 解开资产关联；空列表保持原批量删除错误语义。
	DeleteStacks(ctx context.Context, ids []string) error
	// StackMembership 在 ctx 下读取 assetID 的实际归属，找不到资产返回 ErrNotFound。
	StackMembership(ctx context.Context, assetID string) (domain.StackMembership, error)
	// RemoveStackMember 清空 assetID 的 stackId，资产与文件保留。
	RemoveStackMember(ctx context.Context, assetID string) error
}
