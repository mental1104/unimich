package config

import (
	_ "embed"
	"encoding/json"
	"os"
	"time"
)

//go:embed futo-timezone-names.json
var futoTimezoneNames []byte

// FutoScheduleTimezone 返回冻结 Node/ICU 的进程时区名称；已知小写无效名省略，未知名回退容器默认 UTC。
// TZ 未设置时 scratch 镜像没有系统时区文件，与原默认 UTC 一致；空 TZ 保留 Etc/Unknown。
func FutoScheduleTimezone() *string {
	zone, set := os.LookupEnv("TZ")
	if !set {
		zone = "UTC"
	}
	var names map[string]*string
	if json.Unmarshal(futoTimezoneNames, &names) == nil {
		if value, ok := names[zone]; ok {
			return value
		}
	}
	// 同时接受原 Node 可识别、但冻结 IANA 列表之外的别名；无法解析的 POSIX 名称回退默认。
	if location, e := time.LoadLocation(zone); e == nil {
		value := location.String()
		return &value
	}
	fallback := "UTC"
	return &fallback
}
