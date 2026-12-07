package socketio

import (
	"bytes"
	"encoding/json"
	redis "github.com/zishang520/socket.io/adapters/redis/v3"
	"testing"
	"time"
)

// TestRedisBroadcastDates 对实际 MessagePack Date 扩展及完整广播包解码，验证 JS 毫秒外观和二进制附件保持。
// t 由测试运行器提供，任何时区转换、尾零丢失或附件重编码均使场景失败。
func TestRedisBroadcastDates(t *testing.T) {
	for _, stamp := range []string{"2026-12-06T08:31:12.000Z", "2026-12-06T08:31:12.010Z", "2026-12-06T08:31:12.100Z", "2026-12-06T08:31:12.250Z", "2026-12-06T08:31:12.850Z", "2026-12-06T08:31:12.999Z"} {
		value, e := time.Parse(time.RFC3339Nano, stamp)
		if e != nil {
			t.Fatal(e)
		}
		binary := []byte{0, 255, 10, 20}
		codec := redisDateParser{}
		encoded, e := codec.Encode([]any{"source", map[string]any{"type": 2, "nsp": "/", "data": []any{"on_notification", map[string]any{"createdAt": value.In(time.FixedZone("fixture", 8*3600)), "nested": []any{nil, map[string]any{"date": value}}, "binary": binary}}}, map[string]any{"rooms": []string{"owner"}, "except": []string{}, "flags": map[string]any{}}})
		if e != nil {
			t.Fatal(e)
		}
		var packet *redis.RedisPacket
		if e = codec.Decode(encoded, &packet); e != nil {
			t.Fatal(e)
		}
		body := packet.Packet.Data.([]any)[1].(map[string]any)
		if body["createdAt"] != stamp {
			t.Fatalf("Unexpected Date: %v, expected %s", body["createdAt"], stamp)
		}
		if body["nested"].([]any)[1].(map[string]any)["date"] != stamp {
			t.Fatal("Nested Date changed")
		}
		if !bytes.Equal(body["binary"].([]byte), binary) {
			t.Fatal("Binary attachment changed")
		}
		wire, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		if !bytes.Contains(wire, []byte(`"createdAt":"`+stamp+`"`)) {
			t.Fatal("JSON Date changed")
		}
	}
}
