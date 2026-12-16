package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// PersonStore 保存原人物版本及共享关系；ctx 取消必须终止数据库请求，不执行文件操作。
type PersonStore interface {
	PeopleGraph(context.Context, string) ([]domain.PeopleEdge, error)
	// SearchPeopleByName 在 ctx 下按原 unaccent/pg_trgm 阈值与距离搜索本人版本，最多一百项，不要求已有面孔。
	SearchPeopleByName(context.Context, string, string, bool, bool) ([]domain.Person, error)
	// MergePeopleVersions 返回 groups 的所有 owner 版本，用于保留原跨用户冲突处理，不用于公开读取。
	MergePeopleVersions(ctx context.Context, groups []string) ([]domain.Person, error)
	// MovePersonGroup 在事务内把 owner/source 的人物版本及其资产面孔迁至 target，返回迁后版本。
	MovePersonGroup(ctx context.Context, owner, source, target string) (domain.Person, error)
	// ReassignPersonFaces 仅迁移 owner 自有资产上 source 组面孔到 target，不更新其他用户记录。
	ReassignPersonFaces(ctx context.Context, owner, source, target string) error
	// PersonAccess 返回 viewer 对 owner/group 的权限，roles 为原 read/write/admin 允许集合。
	PersonAccess(ctx context.Context, viewerID, ownerID, groupID string, roles []string) (bool, error)
	// Person 加载 owner/group 及共享资料，缺失返回 ErrNotFound。
	Person(ctx context.Context, ownerID, groupID string) (domain.Person, error)
	// CreatePerson 先建立 owner 的 cluster group 引用，再按 patch 创建版本，保留原两次写入边界。
	CreatePerson(ctx context.Context, ownerID string, patch domain.PersonPatch) (domain.Person, error)
	// UpdatePerson 修改 owner/group 的本地字段；不存在返回 ErrNotFound，不负责共享名称传播。
	UpdatePerson(ctx context.Context, ownerID, groupID string, patch domain.PersonPatch, faceID *string) (domain.Person, error)
	// UpdateSharedPersonNames 将 viewer 的 name/birthDate 传播给已授予 write/admin 的发送者版本。
	UpdateSharedPersonNames(ctx context.Context, viewerID, groupID string, patch domain.PersonPatch) error
	// PersonFeatureFace 在 group/asset 的未删除面孔中选择在线资产的第一条，缺失为 ErrNotFound。
	PersonFeatureFace(ctx context.Context, groupID, assetID string) (string, error)
	// People 返回 viewer 的可见面孔人物列表和分页计数，伙伴与相册访问按原查询计算。
	People(ctx context.Context, viewerID string, query domain.PeopleQuery) (domain.PeoplePage, error)
	// PersonStatistics 返回 viewer 可见的 group 不重复资产数，不包含归档、锁定或已删除的面孔。
	PersonStatistics(ctx context.Context, viewerID, groupID string) (int64, error)
	// PersonThumbnail 返回 viewer 自有缩略图或第一份共享缩略图，空路径表示尚未生成。
	PersonThumbnail(ctx context.Context, viewerID, groupID string) (string, error)
	// DeletePersonVersions 仅删除 owner 的 groups，返回实际缩略图路径供应用清理。
	DeletePersonVersions(ctx context.Context, ownerID string, groups []string) ([]string, error)
	// DeleteEmptyPersonGroups 只清理本次授权的 groups 中无人物版本的组，禁止跨请求全局清理。
	DeleteEmptyPersonGroups(ctx context.Context, groups []string) error
}

// PersonFiles 提供已授权人物派生图的精确删除，不接受原片、目录或任意外部路径。
type PersonFiles interface {
	RemovePersonThumbnail(ctx context.Context, ownerID, groupID, path string) error
}

// PersonJobs 只生产原 worker 的 PersonGenerateThumbnail，不伪造执行完成。
type PersonJobs interface {
	GeneratePersonThumbnail(ctx context.Context, ownerID, groupID string) (string, error)
}
