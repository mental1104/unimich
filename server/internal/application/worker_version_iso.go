package application

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var versionISOYMD = regexp.MustCompile(`^([+-][0-9]{6}|[0-9]{4})(?:-?([0-9]{2})(?:-?([0-9]{2}))?)?(?:[Tt](.+))?$`)
var versionISOWeek = regexp.MustCompile(`^([0-9]{4})-?W([0-9]{2})(?:-?([0-9]))?(?:[Tt](.+))?$`)
var versionISOOrdinal = regexp.MustCompile(`^([0-9]{4})-?([0-9]{3})(?:[Tt](.+))?$`)
var versionISOTime = regexp.MustCompile(`^([0-9]{2})(?::?([0-9]{2})(?::?([0-9]{2})(?:[.,]([0-9]{1,30}))?)?)?([Zz]|[+-][0-9]{2}(?::?[0-9]{2})?)?$`)

// versionISOText 保留原 regex.exec 的 JSON→字符串转换；数组按 JS join，null 数组元素为空。
// 只生成日期解析输入，不执行输入内容或暴露通用脚本能力。
func versionISOText(value any) string {
	switch value := value.(type) {
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(value)
	case nil:
		return "null"
	case []any:
		parts := make([]string, len(value))
		for i, item := range value {
			if item != nil {
				parts[i] = versionISOText(item)
			}
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// versionISOLocal 按原 Luxon fixOffset 用当前 zone 偏移择重复小时，并向前跨过缺失小时。
func versionISOLocal(wall, now time.Time, zone *time.Location) time.Time {
	_, original := now.In(zone).Zone()
	guess := wall.Add(-time.Duration(original) * time.Second).In(zone)
	_, next := guess.Zone()
	if next == original {
		return guess
	}
	guess = guess.Add(-time.Duration(next-original) * time.Second)
	_, final := guess.Zone()
	if next == final {
		return guess
	}
	return wall.Add(-time.Duration(min(next, final)) * time.Second).In(zone)
}

// workerVersionLastCheck 解析原 fromISO 接受的日历、周、ordinal、纯时间及固定/IANA 时区，返回毫秒时刻。
// now 用于缺失日期与本地时区默认值；非法日期、无效 IANA 或 JS Date 范围外返回 false，保持 NaN 节流不命中。
func workerVersionLastCheck(raw json.RawMessage, now time.Time) (time.Time, bool) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return time.Time{}, false
	}
	text := versionISOText(value)
	if text == "" {
		return time.Time{}, false
	}
	var day time.Time
	var timeText string
	dateSet := false
	if match := versionISOYMD.FindStringSubmatch(text); match != nil {
		year, _ := strconv.Atoi(match[1])
		month, dayNumber := 1, 1
		if match[2] != "" {
			month, _ = strconv.Atoi(match[2])
		}
		if match[3] != "" {
			dayNumber, _ = strconv.Atoi(match[3])
		}
		day = time.Date(year, time.Month(month), dayNumber, 0, 0, 0, 0, time.UTC)
		if day.Year() != year || int(day.Month()) != month || day.Day() != dayNumber {
			return time.Time{}, false
		}
		timeText = match[4]
		dateSet = true
	} else if match := versionISOWeek.FindStringSubmatch(text); match != nil {
		year, _ := strconv.Atoi(match[1])
		week, _ := strconv.Atoi(match[2])
		weekday := 1
		if match[3] != "" {
			weekday, _ = strconv.Atoi(match[3])
		}
		if week < 1 || week > 53 || weekday < 1 || weekday > 7 {
			return time.Time{}, false
		}
		jan4 := time.Date(year, 1, 4, 0, 0, 0, 0, time.UTC)
		janWeekday := int(jan4.Weekday())
		if janWeekday == 0 {
			janWeekday = 7
		}
		day = jan4.AddDate(0, 0, (week-1)*7+weekday-janWeekday)
		actualYear, actualWeek := day.ISOWeek()
		if actualYear != year || actualWeek != week {
			return time.Time{}, false
		}
		timeText = match[4]
		dateSet = true
	} else if match := versionISOOrdinal.FindStringSubmatch(text); match != nil {
		year, _ := strconv.Atoi(match[1])
		ordinal, _ := strconv.Atoi(match[2])
		day = time.Date(year, 1, ordinal, 0, 0, 0, 0, time.UTC)
		if ordinal < 1 || day.Year() != year {
			return time.Time{}, false
		}
		timeText = match[3]
		dateSet = true
	} else {
		timeText = text
	}
	zone := now.Location()
	hour, minute, second, millisecond := 0, 0, 0, 0
	if timeText != "" {
		var iana string
		if strings.HasSuffix(timeText, "]") {
			index := strings.LastIndex(timeText, "[")
			if index < 0 {
				return time.Time{}, false
			}
			iana = timeText[index+1 : len(timeText)-1]
			if iana == "" {
				return time.Time{}, false
			}
			timeText = timeText[:index]
		}
		match := versionISOTime.FindStringSubmatch(timeText)
		if match == nil {
			return time.Time{}, false
		}
		hour, _ = strconv.Atoi(match[1])
		minute, _ = strconv.Atoi(match[2])
		second, _ = strconv.Atoi(match[3])
		if match[4] != "" {
			fraction, _ := strconv.ParseFloat("0."+match[4], 64)
			millisecond = int(math.Floor(fraction * 1000))
		}
		if hour > 24 || minute > 59 || second > 59 || millisecond > 999 || hour == 24 && (minute != 0 || second != 0 || millisecond != 0) {
			return time.Time{}, false
		}
		if offset := match[5]; offset != "" {
			seconds := 0
			if offset != "Z" && offset != "z" {
				digits := strings.ReplaceAll(offset[1:], ":", "")
				hours, _ := strconv.Atoi(digits[:2])
				minutes := 0
				if len(digits) > 2 {
					minutes, _ = strconv.Atoi(digits[2:])
				}
				seconds = (hours*60 + minutes) * 60
				if offset[0] == '-' {
					seconds = -seconds
				}
			}
			zone = time.FixedZone("", seconds)
		}
		if iana != "" {
			if iana == "Local" {
				return time.Time{}, false
			}
			var err error
			zone, err = time.LoadLocation(iana)
			if err != nil {
				return time.Time{}, false
			}
		}
	}
	if !dateSet {
		local := now.In(zone)
		day = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	}
	wall := day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(second)*time.Second + time.Duration(millisecond)*time.Millisecond)
	parsed := versionISOLocal(wall, now, zone)
	if parsed.UnixMilli() < -8640000000000000 || parsed.UnixMilli() > 8640000000000000 {
		return time.Time{}, false
	}
	return parsed, true
}
