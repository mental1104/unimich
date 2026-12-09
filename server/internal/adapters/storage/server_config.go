package storage

import (
	"context"
	"encoding/json"
	"go.yaml.in/yaml/v3"
	"os"
)

// ServerConfigFile 只读由进程环境明确指定的配置文件，路径不取自 HTTP 请求。
type ServerConfigFile struct{ Path string }

// ReadServerConfig 在 ctx 有效时读取 YAML/JSON 的 Path 并返回 JSON 对象；不缓存，文件错误直接向上传递。
func (s ServerConfigFile) ReadServerConfig(ctx context.Context) (json.RawMessage, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	raw, e := os.ReadFile(s.Path)
	if e != nil {
		return nil, e
	}
	var value map[string]any
	if e = yaml.Unmarshal(raw, &value); e != nil {
		return nil, e
	}
	return json.Marshal(value)
}
