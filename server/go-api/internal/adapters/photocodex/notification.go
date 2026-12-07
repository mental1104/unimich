package photocodex

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
)

// TurnStatus 仅接受原CLI通知Schema中的四个状态，不把未知字符串当作已完成。
type TurnStatus string

const (
	InProgress  TurnStatus = "inProgress"
	Completed   TurnStatus = "completed"
	Interrupted TurnStatus = "interrupted"
	Failed      TurnStatus = "failed"
)

// Turn 是通知中已校验的轮次身份及状态；原错误正文不进入公开进度或诊断。
type Turn struct {
	ID     string          `json:"id"`
	Status TurnStatus      `json:"status"`
	Error  json.RawMessage `json:"error,omitempty"`
}

// Item 是原通知Schema消费的完成项，只保存身份、类型与可选正文。
type Item struct {
	ID   string  `json:"id"`
	Type string  `json:"type"`
	Text *string `json:"text,omitempty"`
}

// NotificationParams 保留原可空语义：nil代表字段缺失，显式null为无效通知。
type NotificationParams struct {
	ThreadID     *string         `json:"threadId,omitempty"`
	TurnID       *string         `json:"turnId,omitempty"`
	ItemID       *string         `json:"itemId,omitempty"`
	Delta        *string         `json:"delta,omitempty"`
	SummaryIndex *float64        `json:"summaryIndex,omitempty"`
	WillRetry    *bool           `json:"willRetry,omitempty"`
	TokenUsage   json.RawMessage `json:"tokenUsage,omitempty"`
	Turn         *Turn           `json:"turn,omitempty"`
	Item         *Item           `json:"item,omitempty"`
}

// Notification 是已校验的stdio通知，不携带任意Codex命令或内部推理扩展字段。
type Notification struct {
	Method string             `json:"method"`
	Params NotificationParams `json:"params"`
}

var errNotification = errors.New("unsupported Codex notification")

// optionalString 从object的精确key解析可缺省字符串；null、布尔及大小写不同的键不能冒充原字段。
// 返回nil代表键缺失，返回值独立于原始JSON缓冲区；类型不符返回固定内部错误。
func optionalString(object map[string]json.RawMessage, key string) (*string, error) {
	raw, ok := object[key]
	if !ok {
		return nil, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, errNotification
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return nil, errNotification
	}
	return &value, nil
}

// jsonObject 将raw限制为非null对象；JSON map只存在于协议解析边界，不进入应用或通知核心。
func jsonObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var object map[string]json.RawMessage
	e := json.Unmarshal(raw, &object)
	return object, e == nil && object != nil
}

// decodeNotification 对照原codexNotificationSchema解析message；无效通知返回false并被忽略，不关闭有效连接。
// 所有已知键按精确大小写读取，未知字段剔除，不使用Go默认的不区分大小写字段匹配。
func decodeNotification(message map[string]json.RawMessage) (Notification, bool) {
	method, e := optionalString(message, "method")
	if e != nil || method == nil {
		return Notification{}, false
	}
	params, ok := jsonObject(message["params"])
	if !ok {
		return Notification{}, false
	}
	result := Notification{Method: *method}
	result.Params.TokenUsage = params["tokenUsage"]
	for _, field := range []struct {
		key    string
		target **string
	}{
		{"threadId", &result.Params.ThreadID}, {"turnId", &result.Params.TurnID}, {"itemId", &result.Params.ItemID}, {"delta", &result.Params.Delta},
	} {
		value, e := optionalString(params, field.key)
		if e != nil {
			return Notification{}, false
		}
		*field.target = value
	}
	if raw, exists := params["summaryIndex"]; exists {
		var value float64
		// 原Zod number().int()同时要求JS安全整数，不能只用截断后相等来判断整数。
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil || value < 0 || value > 9007199254740991 || math.Trunc(value) != value {
			return Notification{}, false
		}
		result.Params.SummaryIndex = &value
	}
	if raw, exists := params["willRetry"]; exists {
		var value bool
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
			return Notification{}, false
		}
		result.Params.WillRetry = &value
	}
	if raw, exists := params["turn"]; exists {
		turn, ok := jsonObject(raw)
		if !ok {
			return Notification{}, false
		}
		id, e := optionalString(turn, "id")
		if e != nil || id == nil {
			return Notification{}, false
		}
		status, e := optionalString(turn, "status")
		if e != nil || status == nil {
			return Notification{}, false
		}
		switch TurnStatus(*status) {
		case InProgress, Completed, Interrupted, Failed:
		default:
			return Notification{}, false
		}
		result.Params.Turn = &Turn{ID: *id, Status: TurnStatus(*status), Error: turn["error"]}
	}
	if raw, exists := params["item"]; exists {
		item, ok := jsonObject(raw)
		if !ok {
			return Notification{}, false
		}
		id, e := optionalString(item, "id")
		if e != nil || id == nil {
			return Notification{}, false
		}
		typeName, e := optionalString(item, "type")
		if e != nil || typeName == nil {
			return Notification{}, false
		}
		text, e := optionalString(item, "text")
		if e != nil {
			return Notification{}, false
		}
		result.Params.Item = &Item{ID: *id, Type: *typeName, Text: text}
	}
	return result, true
}
