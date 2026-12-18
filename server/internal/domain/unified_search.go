package domain

// UnifiedPosition 是文字渠道中的稳定位置；Rank 从备注4依次降到OCR1。
type UnifiedPosition struct {
	Rank    int
	AfterID string
}
type UnifiedTextPage struct {
	IDs     []string
	Last    UnifiedPosition
	HasNext bool
}
type UnifiedPage struct {
	Page                  SearchPage
	Phase, SemanticStatus string
	NextCursor            *string
}

// UnifiedSession 只存放在私有Valkey命名空间；Key用于绑定游标，Query固定会话条件。
type UnifiedCandidates struct {
	IDs        []string
	Candidates int64
	Complete   bool
}

type UnifiedSession struct {
	Candidates                     int64
	Published                      int64
	Complete                       bool
	ID, Owner, Fingerprint, Status string
	Key                            []byte
	Query                          SmartSearchRequest
	Elevated                       bool
}

type SpeechMatch struct {
	Ordinal int    `json:"ordinal"`
	StartMS int    `json:"startMs"`
	EndMS   int    `json:"endMs"`
	Text    string `json:"text"`
}
type SpeechMatches struct {
	Total int           `json:"total"`
	Cues  []SpeechMatch `json:"cues"`
}
