package domain

import (
	"errors"
	"time"
)

// WorkerCalendarBefore 按原 Luxon minus({days}) 计算 now 本地日历前 days 天，保留毫秒和源偏移选择。
// days 为非负整数；返回原时区的目标时刻，超出 JS Date 可表示范围返回错误，不能误用无效删除窗口。
func WorkerCalendarBefore(now time.Time, days int) (time.Time, error) {
	if days < 0 || days > 100000000 {
		return time.Time{}, errors.New("invalid worker calendar cutoff")
	}
	now = now.Truncate(time.Millisecond)
	// 在 UTC 中构造期望的本地墙钟值，避免 time.Date(location) 对 DST 缺失/重复时刻自行择边。
	wall := time.Date(now.Year(), now.Month(), now.Day()-days, now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), time.UTC)
	if wall.UnixMilli() < -8640000000000000 || wall.UnixMilli() > 8640000000000000 {
		return time.Time{}, errors.New("invalid worker calendar cutoff")
	}
	_, original := now.Zone()
	guess := wall.Add(-time.Duration(original) * time.Second).In(now.Location())
	_, adjusted := guess.Zone()
	if original == adjusted {
		return guess, nil
	}
	guess = guess.Add(-time.Duration(adjusted-original) * time.Second)
	_, final := guess.Zone()
	if adjusted == final {
		return guess, nil
	}
	// Luxon fixOffset 对缺失墙钟时刻取较小偏移，因此向前跨过 DST 空洞；重复时刻优先源偏移。
	return wall.Add(-time.Duration(min(adjusted, final)) * time.Second).In(now.Location()), nil
}
