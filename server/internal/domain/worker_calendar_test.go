package domain

import (
	"testing"
	"time"
	_ "time/tzdata"
)

// TestWorkerCalendarDST 对 t 核验源偏移、缺失小时向前调整、重复小时择边及毫秒截断。
// 原服务真实差分另执行相同删除窗口；此处保留易定位的固定回归输入。
func TestWorkerCalendarDST(t *testing.T) {
	for _, fixture := range []struct{ zone, now, want string }{
		{"America/New_York", "2026-03-14T12:00:00.123456Z", "2026-03-07T13:00:00.123Z"},
		{"America/New_York", "2026-03-15T06:30:00Z", "2026-03-08T07:30:00Z"},
		{"America/New_York", "2026-11-08T06:30:00Z", "2026-11-01T06:30:00Z"},
	} {
		zone, err := time.LoadLocation(fixture.zone)
		if err != nil {
			t.Fatal(err)
		}
		now, err := time.Parse(time.RFC3339Nano, fixture.now)
		if err != nil {
			t.Fatal(err)
		}
		want, err := time.Parse(time.RFC3339Nano, fixture.want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := WorkerCalendarBefore(now.In(zone), 7)
		if err != nil || !got.Equal(want) {
			t.Fatalf("Calendar mismatch: %s got %s %v want %s", fixture.now, got, err, want)
		}
	}
	for _, days := range []int{-1, 100000001} {
		if _, err := WorkerCalendarBefore(time.Now(), days); err == nil {
			t.Fatal("Invalid calendar range accepted")
		}
	}
}
