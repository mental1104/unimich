package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TextEncoder 通过模型服务原公开协议获取 CLIP 向量；不能代理 TypeScript API 或自行伪造模型输出。
type TextEncoder interface {
	// EncodeText 在 ctx 下编码 request；取消、全部端点失败或非法响应均报错，不返回假空向量。
	EncodeText(context.Context, domain.TextEncodingRequest) (string, error)
}

// TextEmbeddingCacheStore 沿用原缓存表，恢复/快照在生命周期阶段运行，不进入搜索命中路径。
type TextEmbeddingCacheStore interface {
	// TextEmbeddingCache 读取 revision 最近使用的最多 limit 条；错误不改变原资产或图像向量。
	TextEmbeddingCache(context.Context, string, int32) ([]domain.TextEmbeddingCacheEntry, error)
	// SaveTextEmbeddingCache 在 ctx 下按原冲突规则保存 rows，保留全表最近一万条可重算缓存。
	SaveTextEmbeddingCache(context.Context, []domain.TextEmbeddingCacheEntry) error
}

// MachineLearningConfiguration 更新原模型端点与健康巡检；实际编码和资源关闭仍由各自端口/持有者负责。
type MachineLearningConfiguration interface {
	// Configure 保存已验证的 settings，停止旧检查并启动新一代，不生成模型预测。
	Configure(domain.MachineLearningEndpoints) error
}
