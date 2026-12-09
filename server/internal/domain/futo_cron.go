package domain

// cron 4.4.0 的字段语法/常量按原许可重新实现；版权与来源见 runtime/notices/cron/。
import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// FutoCron 保存原六字段的有限集合；不是通用插件框架，不接受原 cron 包以外的宏或扩展。
type FutoCron struct{ fields [6]map[int]bool }

var futoCronAliases = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12, "sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
var futoCronPresets = map[string]string{"@yearly": "0 0 0 1 1 *", "@monthly": "0 0 0 1 * *", "@weekly": "0 0 0 * * 0", "@daily": "0 0 0 * * *", "@hourly": "0 0 * * * *", "@minutely": "0 * * * * *", "@secondly": "* * * * * *", "@weekdays": "0 0 0 * * 1-5", "@weekends": "0 0 0 * * 0,6"}
var futoCronAliasPattern = regexp.MustCompile(`[a-z]{1,3}`)
var futoCronRangePattern = regexp.MustCompile(`^(\d+)(?:-(\d+))?(?:/(\d+))?$`)
var futoCronWhitespace = regexp.MustCompile(`[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+`)

// ParseFutoCron 解析原五/六字段、宏、英文别名、集合/范围/步长；失败只返回固定诊断，不输出输入。
// 此函数只做原 CronJob 的暂停构造校验；活跃计划还需 Next 检查未来可执行日期。
func ParseFutoCron(expression string) (FutoCron, error) {
	result := FutoCron{}
	invalid := errors.New("invalid backup cron expression")
	source := strings.ToLower(expression)
	if preset, ok := futoCronPresets[source]; ok {
		source = preset
	}
	badAlias := false
	source = futoCronAliasPattern.ReplaceAllStringFunc(source, func(alias string) string {
		n, ok := futoCronAliases[alias]
		if !ok {
			badAlias = true
		}
		return strconv.Itoa(n)
	})
	if badAlias {
		return result, invalid
	}
	units := strings.Split(strings.Trim(futoCronWhitespace.ReplaceAllString(source, " "), " "), " ")
	if len(units) == 5 {
		units = append([]string{"0"}, units...)
	}
	if len(units) != 6 {
		return result, invalid
	}
	bounds := [][2]int{{0, 59}, {0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for index, unit := range units {
		low, high := bounds[index][0], bounds[index][1]
		result.fields[index] = map[int]bool{}
		for _, part := range strings.Split(unit, ",") {
			if star := strings.IndexByte(part, '*'); star > 0 {
				return result, invalid
			}
		}
		unit = strings.ReplaceAll(unit, "*", strconv.Itoa(low)+"-"+strconv.Itoa(high))
		for _, part := range strings.Split(unit, ",") {
			match := futoCronRangePattern.FindStringSubmatch(part)
			if match == nil {
				return result, invalid
			}
			lower, _ := strconv.ParseFloat(match[1], 64)
			upper := lower
			step := float64(1)
			if match[2] != "" {
				upper, _ = strconv.ParseFloat(match[2], 64)
			} else if match[3] != "" {
				upper = float64(high)
			}
			if match[3] != "" {
				step, _ = strconv.ParseFloat(match[3], 64)
			}
			if lower < float64(low) || lower > float64(high) || upper > float64(high) || lower > upper || step == 0 || math.IsNaN(step) {
				return result, invalid
			}
			for value := lower; value <= upper; value += step {
				n := int(value)
				if index == 5 && n == 7 {
					n = 0
				}
				result.fields[index][n] = true
			}
		}
	}
	return result, nil
}

// dayMatches 保留 cron 对月日/周日同时受限时的 OR 规则；全字段集合按实际集合大小判断。
func (c FutoCron) dayMatches(at time.Time) bool {
	dom, dow := c.fields[3][at.Day()], c.fields[5][int(at.Weekday())]
	if len(c.fields[3]) == 31 {
		return dow
	}
	if len(c.fields[5]) == 7 {
		return dom
	}
	return dom || dow
}

// Matches 判断 at 所在进程时区的整秒是否命中；调用者负责定时器延迟和重复触发控制。
func (c FutoCron) Matches(at time.Time) bool {
	return c.fields[0][at.Second()] && c.fields[1][at.Minute()] && c.fields[2][at.Hour()] && c.fields[4][int(at.Month())] && c.dayMatches(at)
}

// Next 返回 now 后八年内首个实际执行时刻；按日跳过不匹配月份/日期，DST 不存在时间不生成虚假触发。
// 返回 false 表示原活跃计划应在启动时失败；UTC/普通日期已对照，完整 DST 恢复语料另行验收。
func (c FutoCron) Next(now time.Time) (time.Time, bool) {
	end := now.AddDate(8, 0, 0)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for !day.After(end) {
		if c.fields[4][int(day.Month())] && c.dayMatches(day) {
			for hour := 0; hour < 24; hour++ {
				if !c.fields[2][hour] {
					continue
				}
				for minute := 0; minute < 60; minute++ {
					if !c.fields[1][minute] {
						continue
					}
					for second := 0; second < 60; second++ {
						if !c.fields[0][second] {
							continue
						}
						candidate := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, second, 0, now.Location())
						if candidate.Hour() != hour || candidate.Minute() != minute {
							continue
						}
						if candidate.After(now) && !candidate.After(end) {
							return candidate, true
						}
					}
				}
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}
