package socketio

import (
	"github.com/vmihailenco/msgpack/v5"
	redis "github.com/zishang520/socket.io/adapters/redis/v3"
	"time"
)

// redisDateParser 复用原 MessagePack 协议，仅把客户端广播中的 Date 扩展恢复为 JS 三位毫秒字符串。
// 每次解码只修改本消息的数据，不改全局扩展注册、二进制附件或跨服务请求/响应类型；可并发调用。
type redisDateParser struct{}

// Encode 将 value 按原适配器规则编码；出站时间和其他字段不在此重写。
func (redisDateParser) Encode(value any) ([]byte, error) { return msgpack.Marshal(value) }

// Decode 解码 data 到 target；仅处理适配器实际使用的 **RedisPacket 广播，损坏数据原样返回解析错误。
func (redisDateParser) Decode(data []byte, target any) error {
	if e := msgpack.Unmarshal(data, target); e != nil {
		return e
	}
	if packet, ok := target.(**redis.RedisPacket); ok && *packet != nil && (*packet).Packet != nil {
		(*packet).Packet.Data = redisClientDates((*packet).Packet.Data)
	}
	return nil
}

// redisClientDates 在本消息的 JSON 容器中递归恢复 Date；字符串、数字、nil 和 []byte 保持原类型。
// value 来自独立消息的解码结果，调用方拥有这些容器，故可原地更新而不共享可变对象。
func redisClientDates(value any) any {
	switch item := value.(type) {
	case time.Time:
		return item.UTC().Format("2006-01-02T15:04:05.000Z")
	case []any:
		for i, child := range item {
			item[i] = redisClientDates(child)
		}
	case map[string]any:
		for key, child := range item {
			item[key] = redisClientDates(child)
		}
	}
	return value
}
