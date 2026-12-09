package jobqueue

import "context"

// QueueWorkerMotionDelete 在 ctx 下产生原动图 AssetDelete；nil 标志省略字段，不能机械替换成 false。
// 不设置自定义 jobId，不在此调用中删除动图或其他文件，错误向应用返回。
func (b *Background) QueueWorkerMotionDelete(ctx context.Context, id string, deleteOnDisk *bool) error {
	_, err := addObserved(ctx, b.queue, "AssetDelete", struct {
		ID           string `json:"id"`
		DeleteOnDisk *bool  `json:"deleteOnDisk,omitempty"`
	}{id, deleteOnDisk}, nil)
	return err
}
