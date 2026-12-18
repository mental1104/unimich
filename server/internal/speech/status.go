package speech

import "time"

// 只允许管理员读取聚合计数，不返回字幕、文件路径或资产标识。
type Status struct {
	GeneratedAt time.Time `json:"generatedAt"`
	Total       int       `json:"total"`
	Subtitles   int       `json:"subtitles"`
	NoAudio     int       `json:"noAudio"`
	NoSpeech    int       `json:"noSpeech"`
	Uncertain   int       `json:"uncertain"`
	Failed      int       `json:"failed"`
	NAS         int       `json:"nas"`
	GPU         int       `json:"gpu"`
	Running     bool      `json:"running"`
}
