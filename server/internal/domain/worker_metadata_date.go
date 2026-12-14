package domain

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var captureOffset = regexp.MustCompile(`(?i)^(?:UTC)?([+-])([0-9]{1,2})(?::([0-9]{1,2})|([0-9]{2}))?$`)

// CaptureTimeLocation 同时识别编辑接口的 UTC±H[:MM]、旧 EXIF 的 ±HH:MM 和 IANA 时区。
// 非法时区返回 nil，不能按服务器所在时区重新解释已确认的拍摄时间。
func CaptureTimeLocation(zone string) *time.Location {
	if zone == "" {
		return nil
	}
	if strings.EqualFold(zone, "UTC") || strings.EqualFold(zone, "GMT") || zone == "Z" {
		return time.UTC
	}
	if m := captureOffset.FindStringSubmatch(zone); m != nil {
		h, _ := strconv.Atoi(m[2])
		minutes, _ := strconv.Atoi(m[3] + m[4])
		if h > 14 || minutes > 59 || h == 14 && minutes > 0 {
			return nil
		}
		seconds := (h*60 + minutes) * 60
		if m[1] == "-" {
			seconds = -seconds
		}
		if seconds == 0 {
			return time.UTC
		}
		return time.FixedZone(zone, seconds)
	}
	loc, _ := time.LoadLocation(zone)
	return loc
}

// CaptureWallTime 将拍摄地的年月日时分秒存为 UTC 墙钟，保留小数秒。
func CaptureWallTime(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), value.Hour(), value.Minute(), value.Second(), value.Nanosecond(), time.UTC)
}
