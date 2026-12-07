package domain

import "encoding/json"

// PanoramaState 是原私有全景预览状态；ready 不等价于完整 HLS 已生成。
type PanoramaState string

const (
	PanoramaIdle       PanoramaState = "idle"
	PanoramaProcessing PanoramaState = "processing"
	PanoramaReady      PanoramaState = "ready"
	PanoramaFailed     PanoramaState = "failed"
)

// PanoramaReference 绑定已授权资产的源文件指纹；Root/Input 只由服务端构造，不接受 HTTP 路径参数。
type PanoramaReference struct{ Root, Key, Input string }

// PanoramaStreamStatus 保留旧完整缓存及按窗口缓存的公共结构。
// DurationSeconds 为原JSON字段；未提供时省略，已写入null时保留null，避免把失败记录改为成功时长。
type PanoramaStreamStatus struct {
	State           PanoramaState   `json:"state"`
	Complete        bool            `json:"complete"`
	DurationSeconds json.RawMessage `json:"durationSeconds,omitempty"`
}

// PanoramaPreviewVersion 与 PanoramaStreamVersion 保留已存在缓存身份，不因产品改名失效。
const PanoramaPreviewVersion = "template-v1-1920x960"
const PanoramaStreamVersion = "template-v2-qsv-vulkan-hls"

// BrowserAgent 是原诊断日志允许的UA字段，未识别值省略，原始请求头不进入日志。
type BrowserAgent struct {
	Browser        *string `json:"browser,omitempty"`
	BrowserVersion *string `json:"browserVersion,omitempty"`
	OS             *string `json:"os,omitempty"`
	OSVersion      *string `json:"osVersion,omitempty"`
}
