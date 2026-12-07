package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
)

// IntegrityStore 操作原完整性报告和精确关联记录，不创建迁移或运行库扫描。
type IntegrityStore interface {
	// IntegritySummary 在 ctx 下返回三种报告实际计数，缺项补零。
	IntegritySummary(ctx context.Context) (map[string]int64, error)
	// IntegrityPage 在 ctx 下按 query 的类型、包含式 cursor 和 limit+1 查询。
	IntegrityPage(ctx context.Context, query domain.IntegrityQuery) (domain.IntegrityPage, error)
	// IntegrityByID 返回 id 的记录，无行返回 ErrNotFound。
	IntegrityByID(ctx context.Context, id string) (domain.IntegrityItem, error)
	// IntegrityCSV 在 ctx 下将 reportType 的原始行交给 yield；返回回调或查询错误，避免整表载入内存。
	IntegrityCSV(ctx context.Context, reportType string, yield func(domain.IntegrityItem) error) error
	// DeleteIntegrityReport 删除 id 的报告，重复删除不额外报错。
	DeleteIntegrityReport(ctx context.Context, id string) error
	// TrashIntegrityAsset 在 ctx 下将报告精确关联 id 标为 trashed，不删除原片。
	TrashIntegrityAsset(ctx context.Context, id string) error
	// DeleteAssetFile 只删除 id 的文件记录，FK 级联清理报告；本分支不物理删除文件。
	DeleteAssetFile(ctx context.Context, id string) error
	// IntegrityPathTracked 重查 path 是否仍被原片、派生文件或人物图引用。
	IntegrityPathTracked(ctx context.Context, path string) (bool, error)
}

// IntegrityFiles 只接收已经从管理员报告加载的路径，允许原服务支持的外部报告文件。
type IntegrityFiles interface {
	// OpenIntegrityFile 在 ctx 下打开 path，流由调用方关闭；不由请求直接提供路径。
	OpenIntegrityFile(ctx context.Context, path string) (io.ReadSeekCloser, domain.MediaFileStat, error)
	// UnlinkIntegrityFile 在 ctx 下执行 path 的 unlink，ENOENT 为成功，不递归删除目录。
	UnlinkIntegrityFile(ctx context.Context, path string) error
}
