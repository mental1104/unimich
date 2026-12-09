package futorestic

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
)

// Available 在 ctx 下调用实际 version；只缓存成功解析，原版只有 ENOENT 被视作不可用。
// 权限/退出码/JSON 解析错误返回 true 但不缓存，不能把工具异常悄悄降成未安装。
func (c *Client) Available(ctx context.Context) bool {
	c.versionMu.Lock()
	defer c.versionMu.Unlock()
	if c.versionKnown {
		return true
	}
	command := exec.CommandContext(ctx, c.tool, "version", "--json")
	command.Env = resticEnvironment()
	out, e := command.Output()
	if e != nil {
		return !errors.Is(e, os.ErrNotExist)
	}
	var value struct {
		Type    string  `json:"message_type"`
		Version *string `json:"version"`
		Go      *string `json:"go_version"`
		OS      *string `json:"go_os"`
		Arch    *string `json:"go_arch"`
	}
	if json.Unmarshal(out, &value) == nil && value.Type == "version" && value.Version != nil && value.Go != nil && value.OS != nil && value.Arch != nil {
		c.versionKnown = true
	}
	return true
}
