package domain

// ManualJob 保存原手动任务对应的队列、线名和具体负载，调用者不能提供任意 Redis 队列名。
type ManualJob struct {
	Queue, Name string
	Data        ManualJobData
}

// ManualJobData 保留手动任务及旧管理 start 的具体负载；Force 指针区分缺失与 false，空负载序列化成 {}。
type ManualJobData struct {
	ID          string `json:"id,omitempty"`
	Force       *bool  `json:"force,omitempty"`
	RefreshOnly bool   `json:"refreshOnly,omitempty"`
	ReportType  string `json:"type,omitempty"`
}
