package domain

import "time"

// AggregateQuery 只接受显式统计字段，不开放任意搜索表达式。
type AggregateQuery struct {
	GroupBy            []string   `json:"groupBy"`
	Metrics            []string   `json:"metrics"`
	Timezone           string     `json:"timezone"`
	Scope              string     `json:"scope"`
	Deduplication      string     `json:"deduplication"`
	IncludeArchived    bool       `json:"includeArchived"`
	ExcludeScreenshots bool       `json:"excludeScreenshots"`
	Type               string     `json:"type"`
	Model              string     `json:"model"`
	Lens               string     `json:"lensModel"`
	Extension          string     `json:"extension"`
	Favorite           *bool      `json:"isFavorite"`
	After              *time.Time `json:"takenAfter"`
	Before             *time.Time `json:"takenBefore"`
	BucketBy           string     `json:"bucketBy"`
	Boundaries         []float64  `json:"boundaries"`
	Limit              int        `json:"limit"`
	Offset             int        `json:"offset"`
}

// AggregateTable 按 columns 返回紧凑行，空元数据保留 null。
type AggregateTable struct {
	Columns       []string `json:"columns"`
	Rows          [][]any  `json:"rows"`
	Timezone      string   `json:"timezone"`
	Scope         string   `json:"scope"`
	Deduplication string   `json:"deduplication"`
	NextOffset    *int     `json:"nextOffset,omitempty"`
}
