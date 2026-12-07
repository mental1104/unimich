package futostate

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/mental1104/immich/server/go-api/internal/adapters/jsonsyntax"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// legacyUUIDPattern 对应原z.uuid()，含nil/max及大小写；不能把官方客户端路径的v4限定套到旧任务身份。
var legacyUUIDPattern = regexp.MustCompile(`(?i)^([0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

// legacyToID 保留有效旧UUID文本，否则仅为本地id生成v4；NULL、空串和非UUID旧id均生成新身份。
func legacyToID(value sql.NullString) string {
	if value.Valid && legacyUUIDPattern.MatchString(value.String) {
		return value.String
	}
	return domain.NewFutoUUID()
}

// legacyJSONValue 按原JSON.parse解码旧文本，NULL按JSON null处理；数字保留JS Number精度和非有限值语义。
// raw只来自旧SQLite列，不接受用户SQL；损坏文本返回错误，调用者不能跳过该行继续导入。
func legacyJSONValue(raw sql.NullString) (any, error) {
	if !raw.Valid {
		return nil, nil
	}
	if diagnostic := jsonsyntax.ParseMessage([]byte(raw.String)); diagnostic != nil {
		var message string
		if json.Unmarshal(diagnostic, &message) == nil {
			return nil, errors.New("SyntaxError: " + message)
		}
		return nil, errors.New("legacy JSON diagnostic invalid")
	}
	decoder := json.NewDecoder(strings.NewReader(raw.String))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, errors.New("legacy JSON value invalid")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("legacy JSON trailing value")
	}
	if number, ok := value.(json.Number); ok {
		n, _ := number.Float64()
		return n, nil
	}
	return legacyJSONNumbers(value), nil
}

// legacyJSONNumbers 递归按JS双精度归一化JSON数字；溢出在最终JSON.stringify中为null，其他类型保持。
func legacyJSONNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		n, _ := v.Float64()
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil
		}
		return n
	case []any:
		for i, item := range v {
			v[i] = legacyJSONNumbers(item)
		}
		return v
	case map[string]any:
		for key, item := range v {
			v[key] = legacyJSONNumbers(item)
		}
		return v
	default:
		return value
	}
}

// legacyJSON 编码PG将接收的旧JSON值；根null保持SQL NULL，与原pg参数编码相同。
func legacyJSON(value any) (json.RawMessage, error) {
	if value == nil {
		return nil, nil
	}
	// 原pg对根字符串直接绑定文本，对对象才JSON.stringify；保留旧异常JSON的PG拒绝边界。
	if text, ok := value.(string); ok {
		return json.RawMessage(text), nil
	}
	if number, ok := value.(float64); ok && math.IsInf(number, 0) {
		if number < 0 {
			return json.RawMessage("-Infinity"), nil
		}
		return json.RawMessage("Infinity"), nil
	}
	return domain.FutoJSON(value)
}

// legacyTruthy 对JSON值执行原属性覆盖所用的JS真值判断；空数组/对象为true，空串/0/null为false。
func legacyTruthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case float64:
		return v != 0 && !math.IsNaN(v)
	default:
		return true
	}
}

// legacySpread 对有效非null JSON执行原对象展开；字符串保留UTF16索引和孤立代理项，最终由PG校验JSON。
// 原配置/任务在访问null属性时失败，因此null不能静默变成空对象；其余primitive没有可枚举属性。
func legacySpread(value any) (map[string]any, error) {
	if value == nil {
		return nil, errors.New("legacy JSON object is null")
	}
	result := map[string]any{}
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			result[key] = item
		}
	case []any:
		for i, item := range v {
			result[strconv.Itoa(i)] = item
		}
	case string:
		for i, item := range utf16.Encode([]rune(v)) {
			result[strconv.Itoa(i)] = json.RawMessage(fmt.Sprintf(`"\u%04x"`, item))
		}
	}
	return result, nil
}

// legacyIDKey 只把JSON null或字符串映射到旧SQLite文本主键；数值/对象的JS Map键不会等同文本ID。
func legacyIDKey(value any) (sql.NullString, bool) {
	if value == nil {
		return sql.NullString{}, true
	}
	text, ok := value.(string)
	return sql.NullString{String: text, Valid: ok}, ok
}

// legacyParseInt 保留原无radix Number.parseInt：去JS空白、可选符号、0x前缀及首段数字；无数字/溢出返回null。
func legacyParseInt(value sql.NullString) any {
	if !value.Valid {
		return nil
	}
	text := strings.TrimLeftFunc(value.String, func(r rune) bool {
		return r == '\uFEFF' || r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' || r == ' ' || r == '\u00a0' || r == '\u1680' || r >= '\u2000' && r <= '\u200a' || r == '\u2028' || r == '\u2029' || r == '\u202f' || r == '\u205f' || r == '\u3000'
	})
	negative := false
	if len(text) > 0 && (text[0] == '+' || text[0] == '-') {
		negative = text[0] == '-'
		text = text[1:]
	}
	radix := 10
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		radix = 16
		text = text[2:]
	}
	end := 0
	for end < len(text) {
		c := text[end]
		if c >= '0' && c <= '9' || radix == 16 && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			end++
		} else {
			break
		}
	}
	if end == 0 {
		return nil
	}
	integer, ok := new(big.Int).SetString(text[:end], radix)
	if !ok {
		return nil
	}
	if negative {
		integer.Neg(integer)
	}
	number, _ := new(big.Float).SetInt(integer).Float64()
	if math.IsInf(number, 0) {
		return nil
	}
	return number
}

// legacySQLNumber 将原JS数字转为PG文本参数，保留NULL及非整数错误；不提前截断或按Go整数精度修复旧数据。
func legacySQLNumber(value sql.NullFloat64) any {
	if !value.Valid {
		return nil
	}
	return strconv.FormatFloat(value.Float64, 'f', -1, 64)
}

// legacyDateOrNull 与原value||null一致；日期仍交由PG解析，空串不伪造成epoch。
func legacyDateOrNull(value sql.NullString) sql.NullString {
	if value.Valid && value.String != "" {
		return value
	}
	return sql.NullString{}
}

// legacyConfigJSON 为原配置键包装JSON；unknown不导入，布尔标记按“存在即true”处理而不解释旧字符串内容。
func legacyConfigJSON(row legacyConfigRow) (json.RawMessage, bool, error) {
	if !row.key.Valid {
		return nil, false, nil
	}
	var value any
	switch row.key.String {
	case "encryption-key":
		value = struct {
			Key sqlTextJSON `json:"key"`
		}{sqlTextJSON{row.value}}
	case "onboarded-key":
		value = map[string]bool{"isOnboarded": true}
	case "telemetry":
		value = struct {
			Level sqlTextJSON `json:"level"`
		}{sqlTextJSON{row.value}}
	case "skipped-onboarding-extra-config":
		value = map[string]bool{"isSkipped": true}
	case "ignored-immich-database-dump-warning":
		value = map[string]bool{"isIgnored": true}
	case "restic-o-rest-connections":
		value = map[string]any{"connections": legacyParseInt(row.value)}
	case "support-mode":
		var err error
		value, err = legacyJSONValue(row.value)
		if err != nil {
			return nil, false, err
		}
	case "restore-awaiting-continue":
		value = map[string]bool{"isAwaiting": true}
	default:
		return nil, false, nil
	}
	raw, err := legacyJSON(value)
	return raw, true, err
}

// sqlTextJSON 为旧配置中的可空字符串提供JSON null；它只用于JSON载荷，不改变SQL绑定行为。
type sqlTextJSON struct{ value sql.NullString }

// MarshalJSON 将value原样编码或输出null，不把sql.NullString内部字段泄露到配置。
func (v sqlTextJSON) MarshalJSON() ([]byte, error) {
	if !v.value.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(v.value.String)
}

// legacyRawJSON 规范化单个旧JSON列，保留来源错误，供计划准备阶段在任何PG写入前失败。
func legacyRawJSON(value sql.NullString) (json.RawMessage, error) {
	parsed, err := legacyJSONValue(value)
	if err != nil {
		return nil, err
	}
	return legacyJSON(parsed)
}
