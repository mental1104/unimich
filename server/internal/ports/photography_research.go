package ports

import "context"

// 摄影查询只消费持久结果，分批读取，不得接入推理。
type ResearchScope struct{ Models, IDs []string }

type ResearchAssets interface {
	ScanResearch(context.Context, string, ResearchScope, []string, string, string, func([]ResearchPhoto) error) error
}
type ResearchIndex interface {
	OpenResearch(context.Context) (ResearchReader, error)
	SavePreference(context.Context, string, BlindPreference) error
	ResearchScene(context.Context, string, string, string) ([]ReviewEntry, error)
}
type ResearchPhoto struct {
	ID, Version, Aperture, Shutter string
	Values                         map[string]any
}
type ResearchEnrichment struct {
	Frame  FramingEntry
	Review *ReviewEntry
}
type ResearchFilter struct {
	Field  string `json:"field"`
	Bucket string `json:"bucket"`
}
type ResearchQuery struct {
	PortraitSummary bool             `json:"portraitSummary,omitempty"`
	Evidence        bool             `json:"evidence,omitempty"`
	From            string           `json:"from,omitempty"`
	To              string           `json:"to,omitempty"`
	X               string           `json:"x"`
	Y               string           `json:"y,omitempty"`
	Filters         []ResearchFilter `json:"filters,omitempty"`
	Selection       []ResearchFilter `json:"selection,omitempty"`
	Sort            string           `json:"sort"`
	Seed            string           `json:"seed"`
	Offset          int              `json:"offset"`
	Limit           int              `json:"limit"`
}
type ResearchField struct {
	ID          string    `json:"id"`
	Group       string    `json:"group"`
	Unit        string    `json:"unit"`
	Source      string    `json:"source"`
	Version     int       `json:"version"`
	Edges       []float64 `json:"edges,omitempty"`
	Unavailable bool      `json:"unavailable,omitempty"`
}
type ResearchCell struct {
	X     string `json:"x"`
	Y     string `json:"y"`
	Count int    `json:"count"`
}
type PhotoEvidence struct {
	Portrait *PortraitGuide   `json:"portraitGuide,omitempty"`
	Outlines [][]FramingPoint `json:"outlines,omitempty"`
	Guide    *OutlineGuide    `json:"guide,omitempty"`
	Anchor   *FramingPoint    `json:"anchor,omitempty"`
	Subject  *FramingPoint    `json:"subject,omitempty"`
	Review   bool             `json:"review,omitempty"`
	Points   []FramingSubject `json:"points,omitempty"`
}
type OutlineGuide struct {
	From FramingPoint `json:"from"`
	To   FramingPoint `json:"to"`
}
type ResearchSample struct {
	Evidence *PhotoEvidence `json:"evidence,omitempty"`
	ID       string         `json:"id"`
	Version  string         `json:"version"`
	Scene    string         `json:"scene,omitempty"`
	X        any            `json:"x"`
	Y        any            `json:"y"`
}
type ResearchResult struct {
	Covers     map[string]FramingKey     `json:"covers,omitempty"`
	Facets     map[string]map[string]int `json:"facets"`
	Total      int                       `json:"total"`
	Valid      int                       `json:"valid"`
	MissingX   int                       `json:"missingX"`
	MissingY   int                       `json:"missingY"`
	Cells      []ResearchCell            `json:"cells"`
	Photos     []ResearchSample          `json:"photos"`
	Matched    int                       `json:"matched"`
	NextOffset *int                      `json:"nextOffset"`
	ElapsedMS  int64                     `json:"elapsedMs"`
	Recipe     int                       `json:"recipe"`
}
type BlindPreference struct {
	A      FramingKey `json:"a"`
	B      FramingKey `json:"b"`
	Winner string     `json:"winner"`
}

type ResearchReader interface {
	Batch(context.Context, string, []FramingKey) (map[string]ResearchEnrichment, error)
	Close() error
}
