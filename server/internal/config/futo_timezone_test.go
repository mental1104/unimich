package config

import "testing"

// TestFutoScheduleTimezone 核验冻结 Node 的别名、空值和无效小写省略；输入均为公开时区名，不访问生产配置。
func TestFutoScheduleTimezone(t *testing.T) {
	for _, tc := range []struct {
		zone, want string
		missing    bool
	}{
		{"UTC", "UTC", false}, {"Etc/UTC", "UTC", false}, {"US/Eastern", "America/New_York", false}, {"Asia/Shanghai", "Asia/Shanghai", false}, {"asia/shanghai", "", true}, {"GMT+8", "+08:00", false}, {"GMT-8", "-08:00", false}, {"", "Etc/Unknown", false}, {"Invalid/1970", "UTC", false},
	} {
		// 子用例不并行，进程环境只由当前测试顺序修改并由 testing 恢复。
		t.Run(tc.zone, func(t *testing.T) {
			t.Setenv("TZ", tc.zone)
			got := FutoScheduleTimezone()
			if tc.missing {
				if got != nil {
					t.Fatal("invalid lowercase timezone must be omitted")
				}
				return
			}
			if got == nil || *got != tc.want {
				t.Fatalf("unexpected timezone for %q", tc.zone)
			}
		})
	}
}
