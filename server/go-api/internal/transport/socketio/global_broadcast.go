package socketio

import (
	"context"
	baseadapter "github.com/zishang520/socket.io/adapters/adapter/v3"
	"github.com/zishang520/socket.io/adapters/redis/v3/adapter"
	"github.com/zishang520/socket.io/servers/socket/v3"
	"time"
)

// subscribeGlobal 订阅原 Node adapter 的全局频道并确认就绪；v3.0.6 忽略与频道前缀等长的广播，所以补独立接收。
// 仅处理精确全局频道，房间频道仍交原 adapter；升级依赖修复此行为时必须同时移除该补丁以免重复。
func (s *Server) subscribeGlobal() error {
	s.global = s.redis.Subscribe(s.ctx, "socket.io#/#")
	ready, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	if _, e := s.global.Receive(ready); e != nil {
		return e
	}
	root := s.server.Of("/", nil).Adapter().(adapter.RedisAdapter)
	s.globalDone = make(chan struct{})
	go func() {
		defer close(s.globalDone)
		for {
			message, e := s.global.ReceiveMessage(s.ctx)
			if e != nil {
				if s.ctx.Err() != nil {
					return
				}
				continue
			}
			var packet *adapter.Packet
			if e = root.Parser().Decode([]byte(message.Payload), &packet); e != nil || packet == nil || packet.Packet == nil || packet.Uid == root.Uid() {
				continue
			}
			if packet.Packet.Nsp != "" && packet.Packet.Nsp != "/" {
				continue
			}
			packet.Packet.Nsp = "/"
			options := baseadapter.DecodeOptions(packet.Opts)
			if options.Flags == nil {
				options.Flags = &socket.BroadcastFlags{}
			}
			options.Flags.Local = true
			root.Broadcast(packet.Packet, options)
		}
	}()
	return nil
}
