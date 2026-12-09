package jobqueue

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// newProducerRedisClient 为addr及其认证/db建立队列命令连接，poolSize保留各生产者原并发上限。
// 原ioredis默认允许20次连接重试；Go默认3次会在短暂断连后提前失败并丢失通知投递。
// 只让Redis驱动重试可重试的传输错误，不重跑业务写入或广播，不重试NOPERM等确定的命令错误。
// 原版指数退避上限5秒；此处使用Go驱动的有界抖动退避，具体毫秒序列不宣称与Node一致。
// 调用者拥有返回连接并必须Close；请求取消/截止继续通过ContextTimeoutEnabled传入驱动。
func newProducerRedisClient(addr, username, password string, db, poolSize int) *redis.Client {
	client := redis.NewClient(&redis.Options{
		Addr: addr, Username: username, Password: password, DB: db, PoolSize: poolSize,
		MaxRetries: 20, MinRetryBackoff: 50 * time.Millisecond, MaxRetryBackoff: 5 * time.Second,
		ContextTimeoutEnabled: true,
	})
	client.AddHook(connectionHandshakeHook{})
	return client
}

// singleConnectionCommand 保留原命令解析/结果，只禁止在同一失效连接上重复握手。
// 外层普通命令仍由Redis驱动重试并取得新连接，不把握手的20次尝试嵌套进每次命令重试。
type singleConnectionCommand struct{ redis.Cmder }

// NoRetry 指示固定连接的握手失败后立即交还外层连接池；不改变普通队列命令的重试预算。
func (singleConnectionCommand) NoRetry() bool { return true }

// connectionHandshakeHook 使用驱动扩展点修正固定连接的重试范围，不改第三方代码或Redis协议。
type connectionHandshakeHook struct{}

// handshakeCommand 对cmd返回适当的执行视图；这些命令仅用于本生产者连接初始化。
func handshakeCommand(cmd redis.Cmder) redis.Cmder {
	switch cmd.Name() {
	case "hello", "auth", "select", "client":
		return singleConnectionCommand{cmd}
	default:
		return cmd
	}
}

// DialHook 保持next原有拨号和取消行为。
func (connectionHandshakeHook) DialHook(next redis.DialHook) redis.DialHook { return next }

// ProcessHook 仅调整固定连接握手；ctx及原结果对象保持不变。
func (connectionHandshakeHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error { return next(ctx, handshakeCommand(cmd)) }
}

// ProcessPipelineHook 同样保留初始化管道中原命令结果，遇到失效连接交由外层重新拨号。
func (connectionHandshakeHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, commands []redis.Cmder) error {
		views := make([]redis.Cmder, len(commands))
		for i, cmd := range commands {
			views[i] = handshakeCommand(cmd)
		}
		return next(ctx, views)
	}
}
