package postgres

import (
	"bytes"
	"encoding/json"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// syncProjectionTime 按原pg Date序列化为UTC毫秒；只接收sqlc已解码的有效时间，不从客户端字符串推断。
func syncProjectionTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000Z")
}

// syncProjectionTimePtr 保留原SQL NULL，不将缺失时间变成零值日期。
func syncProjectionTimePtr(value *time.Time) any {
	if value == nil {
		return nil
	}
	return syncProjectionTime(*value)
}

// syncProjectionDate 将有效PG date按原Node驱动的UTC毫秒格式输出；NULL保持null，不缩成日期字符串。
func syncProjectionDate(value pgtype.Date) any {
	if !value.Valid {
		return nil
	}
	return syncProjectionTime(value.Time)
}

// syncProjectionIntPtr 对原pg bigint按JavaScript Number转换，可空值保持null。
func syncProjectionIntPtr(value *int64) any {
	if value == nil {
		return nil
	}
	return float64(*value)
}

// syncProjectionJSON 只解码PostgreSQL已验证的JSON列；先保留Number再按原JSON.parse/Stringify处理极大数值。
func syncProjectionJSON(raw []byte) any {
	if raw == nil {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var result any
	if decoder.Decode(&result) != nil {
		return json.RawMessage(raw)
	}
	return syncProjectionValue(result)
}

// syncProjectionValue 保留float4的32位最短表示及JSON对象/数组，非有限浮点按原JSON.stringify变成null。
// 只处理已知投影值，不用反射序列化任意数据库模型或跳过未知字段。
func syncProjectionValue(value any) any {
	switch v := value.(type) {
	case json.Number:
		n, _ := v.Float64()
		if math.IsInf(n, 0) || math.IsNaN(n) {
			return nil
		}
		return n
	case float32:
		if math.IsInf(float64(v), 0) || math.IsNaN(float64(v)) {
			return nil
		}
		return v
	case *float32:
		if v == nil {
			return nil
		}
		return syncProjectionValue(*v)
	case float64:
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return nil
		}
		return v
	case *float64:
		if v == nil {
			return nil
		}
		return syncProjectionValue(*v)
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = syncProjectionValue(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = syncProjectionValue(item)
		}
		return out
	default:
		return value
	}
}

// syncProjectionRow 将生成器的固定字段白名单编码为原协议JSON；cursor只用于分页/ACK，不随意泄露到载荷。
func syncProjectionRow(cursor string, fields map[string]any) (domain.SyncProjectionRow, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(syncProjectionValue(fields)); err != nil {
		return domain.SyncProjectionRow{}, err
	}
	raw := bytes.TrimSuffix(out.Bytes(), []byte{'\n'})
	return domain.SyncProjectionRow{Cursor: cursor, Data: domain.SyncProjection{JSON: raw}}, nil
}
