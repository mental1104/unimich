// Package futorestic 调用冻结的原 Restic 工具，不代理 TypeScript API 或在命令参数中传递密钥。
package futorestic

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"os/exec"
	"strconv"
	"sync"
)

// Client 使用原独立缓存目录和连接数配置；子进程由请求 ctx 取消，不遗留后台进程。
type Client struct {
	versionMu    sync.Mutex
	versionKnown bool
	tool, cache  string
	store        ports.FutoConfigStore
	resolver     ports.FutoResticOptionsResolver
}

// New 注入绝对工具/缓存路径及原配置依赖，不做网络或密钥读写。
func New(tool, cache string, store ports.FutoConfigStore, resolver ports.FutoResticOptionsResolver) *Client {
	return &Client{tool: tool, cache: cache, store: store, resolver: resolver}
}

// Init 在 ctx 下执行真实加密仓库初始化，password 仅通过子进程环境传递，不收集原始错误正文。
func (c *Client) Init(ctx context.Context, endpoint, password string, placement domain.FutoPlacement) error {
	override, e := c.store.FutoConnectionsOverride(ctx)
	if e != nil {
		return e
	}
	var connections float64
	if override != nil {
		connections = float64(*override)
	} else {
		connections, _ = c.resolver.Resolve(ctx, placement)
	}
	// 原init也调用完整getResticOptions，虽不传pack-size，未知拓扑仍必须在启动工具前失败。
	if _, e := c.resolver.PackSize(ctx, placement); e != nil {
		return e
	}
	command := exec.CommandContext(ctx, c.tool, "init", "--json", "--option", "rest.connections="+strconv.FormatFloat(connections, 'f', -1, 64), "--cache-dir", c.cache)
	command.Env = append(resticEnvironment(), "RESTIC_PASSWORD="+password, "RESTIC_REPOSITORY="+endpoint)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if e := command.Run(); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("backup repository initialization failed")
	}
	return nil
}
