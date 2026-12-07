package application

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
	"sync"
	"time"
)

// FutoSchedules 管理原计划与进程内时钟，等待实际入队任务终态；不冒充备份执行器。
type FutoSchedules struct {
	parent    context.Context
	hasLock   func() bool
	events    ports.FutoScheduleEvents
	telemetry ports.FutoScheduleTelemetry
	location  *time.Location
	mutex     sync.Mutex
	entries   map[string]*futoScheduleEntry
	cancel    context.CancelFunc
	waiting   sync.WaitGroup
	store     ports.FutoScheduleStore
	timezone  *string
}

// NewFutoSchedules 注入进程 parent、原存储、公开 zone、实际锁判断、事件与遥测；构造不启动时钟。
func NewFutoSchedules(parent context.Context, store ports.FutoScheduleStore, zone *string, hasLock func() bool, events ports.FutoScheduleEvents, telemetry ports.FutoScheduleTelemetry) *FutoSchedules {
	location := time.UTC
	if zone != nil {
		if parsed, e := time.LoadLocation(*zone); e == nil {
			location = parsed
		} else if parsed, e := time.Parse("-07:00", *zone); e == nil {
			_, offset := parsed.Zone()
			location = time.FixedZone(*zone, offset)
		}
	}
	return &FutoSchedules{parent: parent, store: store, timezone: zone, hasLock: hasLock, events: events, telemetry: telemetry, location: location, entries: map[string]*futoScheduleEntry{}}
}

// scheduleIdentityText 按原模板字符串转换 id；缺失使用 undefined，null/数组/对象保留 JavaScript 字符串语义。
// value 为已解码 JSON，nested 仅用于数组项的 null 转为空串，不输出或保存身份。
func scheduleIdentityText(value any, nested bool) string {
	switch v := value.(type) {
	case nil:
		if nested {
			return ""
		}
		return "null"
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64:
		// JSON 编码采用 JavaScript 相同的十进制/指数阈值，并移除指数中的多余前导零。
		b, _ := json.Marshal(v)
		return string(b)
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			parts[i] = scheduleIdentityText(item, true)
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// scheduleDefaults 按原 SHA-256 的前三个大端 uint32 取余，installation 为原安装 JSON，不生成或输出新身份。
func scheduleDefaults(installation json.RawMessage) (domain.FutoScheduleDefaults, error) {
	var value any
	if e := json.Unmarshal(installation, &value); e != nil {
		return domain.FutoScheduleDefaults{}, e
	}
	text := "undefined"
	if object, ok := value.(map[string]any); ok {
		if id, exists := object["id"]; exists {
			text = scheduleIdentityText(id, false)
		}
	} else if value == nil {
		return domain.FutoScheduleDefaults{}, fmt.Errorf("invalid backup installation configuration")
	}
	hash := sha256.Sum256([]byte("backup-schedule:" + text))
	minute := binary.BigEndian.Uint32(hash[:4]) % 60
	weekday := binary.BigEndian.Uint32(hash[4:8]) % 7
	day := binary.BigEndian.Uint32(hash[8:12])%28 + 1
	return domain.FutoScheduleDefaults{Daily: fmt.Sprintf("%d 3 * * *", minute), Weekly: fmt.Sprintf("%d 3 * * %d", minute, weekday), Monthly: fmt.Sprintf("%d 3 %d * *", minute, day)}, nil
}

// List 在 ctx 下先读取计划再解析原安装身份，与原顺序一致；错误传播，不把依赖故障伪装为空列表。
func (s *FutoSchedules) List(ctx context.Context) (domain.FutoScheduleList, error) {
	out := domain.FutoScheduleList{Timezone: s.timezone}
	var e error
	out.Schedules, e = s.store.FutoSchedules(ctx)
	if e != nil {
		return out, e
	}
	identity, e := s.store.FutoScheduleIdentity(ctx)
	if e != nil {
		return out, e
	}
	out.Defaults, e = scheduleDefaults(identity)
	return out, e
}
