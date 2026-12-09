package httpapi

import (
	"regexp"
	"strings"
	"time"
)

// searchISODateShape 沿用原 Zod ISO datetime(offset:true) 的时间形状：秒可省略，只接受点号小数和有效偏移。
// 日历日期仍交给时间解析器校验，禁止把标准库较宽松的逗号小数或 24 小时偏移带入搜索。
var searchISODateShape = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T([01][0-9]|2[0-3]):[0-5][0-9](:[0-5][0-9](\.[0-9]+)?)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

// parseSearchDate 将 value 校验为原 ISO 日期并保留 JS Date 的毫秒精度，返回 UTC 时间或边界错误。
func parseSearchDate(value string) (time.Time, error) {
	if !searchISODateShape.MatchString(value) {
		return time.Time{}, invalidBody()
	}
	if len(value) > 16 && value[16] != ':' {
		value = value[:16] + ":00" + value[16:]
	}
	// JS Date 只保留小数前三位；先裁剪可避免 Go 解析超长小数时接受精度不同的结果。
	if dot := strings.IndexByte(value, '.'); dot >= 0 {
		end := dot + 1
		for end < len(value) && value[end] >= '0' && value[end] <= '9' {
			end++
		}
		if end-dot-1 > 3 {
			value = value[:dot+4] + value[end:]
		}
	}
	date, e := time.Parse(time.RFC3339Nano, value)
	if e != nil {
		return time.Time{}, invalidBody()
	}
	return date.UTC().Truncate(time.Millisecond), nil
}
