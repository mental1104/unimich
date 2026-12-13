package domain

import "time"

// TimelineDateTask 保留原独立日期固化任务名，不并入官方元数据队列。
const TimelineDateTask = "timeline-date-freeze"

// TimelineDateMaxConcurrency 限制日期固化的全局并发，也是未配置时的默认值。
const TimelineDateMaxConcurrency = 8

// 日期队列仍用 skipped 终态，区分已核验原片和无法安全补写的原因。
const (
	TimelineVideoPresent    WorkerJobOutcome = "TIMELINE_VIDEO_PRESENT"
	TimelineVideoMissing    WorkerJobOutcome = "TIMELINE_VIDEO_MISSING"
	TimelineExifPresent     WorkerJobOutcome = "TIMELINE_EXIF_PRESENT"
	TimelineSharedDate      WorkerJobOutcome = "TIMELINE_SHARED_DATE"
	TimelineExifProtected   WorkerJobOutcome = "TIMELINE_EXIF_PROTECTED"
	TimelineExifUnsupported WorkerJobOutcome = "TIMELINE_EXIF_UNSUPPORTED"
)

// TimelineDateTotals 主进度只统计在线、未删除且非隐藏的图片和视频，保留历史账本。
type TimelineDateTotals struct {
	// 视频是总数的子集。数据库日期不证明视频内嵌时间。
	VideoDatabaseOnly int64 `json:"videoDatabaseOnly"`
	VideoConfirmed    int64 `json:"videoConfirmed"`
	HiddenVideos      int64 `json:"hiddenVideos"`
	VideoProcessed    int64 `json:"videoProcessed"`
	VideoExisting     int64 `json:"videoExisting"`
	VideoMissing      int64 `json:"videoMissing"`
	VideoFailed       int64 `json:"videoFailed"`
	Videos            int64 `json:"videos"`
	VideoDates        int64 `json:"videoDates"`
	Written           int64 `json:"written"`
	Existing          int64 `json:"existing"`
	DatabaseOnly      int64 `json:"databaseOnly"`
	Linked            int64 `json:"linked"`
	Protected         int64 `json:"protected"`
	Unsupported       int64 `json:"unsupported"`
	Total             int64 `json:"total"`
	Frozen            int64 `json:"frozen"`
	Completed         int64 `json:"completed"`
	Skipped           int64 `json:"skipped"`
	Failed            int64 `json:"failed"`
	Running           int64 `json:"running"`
	Queued            int64 `json:"queued"`
}

// TimelineDateProgress 是原控制面公开状态，停用时仍返回数据库计数但控制字段为 false/null。
type TimelineDateProgress struct {
	Enabled bool `json:"enabled"`
	TimelineDateTotals
	Backfill    bool    `json:"backfill"`
	ActivatedAt *string `json:"activatedAt"`
	State       string  `json:"state"`
}

// TimelineDateControl 是原 Redis 控制哈希和原生暂停标记的读取结果，不自行更换启用时刻。
type TimelineDateControl struct {
	Enabled, Paused, Backfill bool
	ActivatedAt               *string
}

// TimelineDateJob 保存原生作业的当前状态及原失败原因；不存在不等于可伪造完成。
type TimelineDateJob struct {
	Exists              bool
	State, FailedReason string
}

// TimelineDateCandidate 保留发现器的原资产顺序及原账本是否存在，避免重复递增已排队任务的代次。
type TimelineDateCandidate struct {
	ID      string
	HasTask bool
}

// ValidOriginalDate 仅认可原片 EXIF ExifIFD 中的完整拍摄时间。XMP 和旁车不能作为写入证据。
func ValidOriginalDate(text string) bool {
	if len(text) < 19 {
		return false
	}
	stamp, err := time.Parse("2006:01:02 15:04:05", text)
	return err == nil && stamp.Year() >= 1900
}
