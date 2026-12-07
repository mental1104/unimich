package domain

// FutoSchedulePatch 保留原 partial DTO 的字段存在性；Repositories 为 nil 时不改关联，空切片表示清空。
type FutoSchedulePatch struct {
	Name         *string
	Paused       *bool
	Cron         *string
	Repositories *[]string
}

// FutoScheduleDefaults 是按原安装身份分散的三个 cron 预设，不会启动调度器。
type FutoScheduleDefaults struct {
	Daily   string `json:"daily"`
	Weekly  string `json:"weekly"`
	Monthly string `json:"monthly"`
}

// FutoScheduleList 保留原计划顺序和可省略的进程时区；不合成任务或计划状态。
type FutoScheduleList struct {
	Schedules []FutoScheduleStatus `json:"schedules"`
	Defaults  FutoScheduleDefaults `json:"defaults"`
	Timezone  *string              `json:"tz,omitempty"`
}
