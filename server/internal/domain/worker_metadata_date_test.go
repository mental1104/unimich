package domain

import (
	"testing"
	"time"
)

func TestCaptureTimeLocation(t *testing.T) {
	instant := time.Date(2022, 4, 1, 20, 5, 6, 123456000, time.UTC)
	for zone, minutes := range map[string]int{
		"UTC": 0, "UTC+0": 0, "Z": 0, "GMT": 0, "+00:00": 0,
		"UTC+8": 480, "UTC+08:00": 480, "+08:00": 480, "+0800": 480, "Asia/Shanghai": 480,
		"UTC+5:5": 305, "+05:45": 345, "UTC-0:30": -30, "-03:30": -210,
		"America/New_York": -240, "+14:00": 840,
	} {
		t.Run(zone, func(t *testing.T) {
			loc := CaptureTimeLocation(zone)
			if loc == nil {
				t.Fatal("expected location")
			}
			wall := CaptureWallTime(instant.In(loc))
			if wall.Location() != time.UTC || !wall.Equal(instant.Add(time.Duration(minutes)*time.Minute)) {
				t.Fatalf("wall time = %v", wall)
			}
		})
	}
	for _, zone := range []string{"", "No/SuchPlace", "UTC+8:60", "UTC+15", "-14:01", "+99:99", "-"} {
		if got := CaptureTimeLocation(zone); got != nil {
			t.Fatalf("invalid zone %q parsed as %v", zone, got)
		}
	}
}
