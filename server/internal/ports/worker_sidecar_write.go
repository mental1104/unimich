package ports

import (
	"context"
	"encoding/json"
)

// WorkerSidecarExif 是写入用的原 EXIF 快照；指针/切片的 nil 保留数据库 NULL，不能变成字段未选中。
type WorkerSidecarExif struct {
	Description                             string
	DateTimeOriginal, TimeZone, Make, Model *string
	// PostgreSQL JSON 将非有限浮点数表示为字符串；这里只透传，不把原库合法值解码成 Go float 后报错。
	Latitude, Longitude json.RawMessage
	Rating              *int
	Tags                []*string
}

// WorkerSidecarWriteAsset 只含写入所需资产/EXIF/侧车快照；缺少 EXIF 的资产由仓库返回 nil。
type WorkerSidecarWriteAsset struct {
	WorkerSidecarAsset
	Exif WorkerSidecarExif
}

// WorkerSidecarSource 是写入后重新读取的原文件名；读取时点不能提前到写入前。
type WorkerSidecarSource struct{ OriginalPath, OriginalFileName string }

// WorkerSidecarWriteStore 在 ctx 下读取原快照和独立提交文件引用/编辑锁；不对整条流程加事务。
type WorkerSidecarWriteStore interface {
	WorkerSidecarForWrite(ctx context.Context, id string) (*WorkerSidecarWriteAsset, error)
	WorkerSidecarLocks(ctx context.Context, id string) ([]string, error)
	SaveWorkerSidecar(ctx context.Context, id, path string) error
	WorkerSidecarSource(ctx context.Context, id string) (*WorkerSidecarSource, error)
	UnlockWorkerSidecarProperties(ctx context.Context, id string, properties []string) error
}

// WorkerSidecarTagWriter 仅写原固定标签集合；tags 的 nil 值表示显式清除，不等于未选中的键。
// ctx 取消返回错误；普通写入失败为 false，调用方必须保留编辑锁，不能假定任务重试一定会成功。
type WorkerSidecarTagWriter interface {
	WriteWorkerSidecarTags(ctx context.Context, path string, tags map[string]any) (bool, error)
}
