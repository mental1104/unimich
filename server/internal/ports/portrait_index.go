package ports

import "context"

// 主构图只保存分组和证据引用，不复制原图或掩码。
type PortraitFeature struct {
	Guide *PortraitGuide `json:"guide,omitempty"`
	FramingKey
	Topic, Shot, Placement, Scene string
	Axis                          *OutlineGuide
	Digest                        string
	Thirds                        [4]string
}
type PortraitSnapshot struct {
	Revision string
	Owners   map[string]map[string]PortraitFeature
}
type PortraitStore interface {
	ResearchIndex
	ResearchRevision() string
	LoadPortraits() (*PortraitSnapshot, error)
	PublishPortraits(*PortraitSnapshot) error
}
type PortraitInputs interface {
	PortraitSources(context.Context) (map[string]map[string]PortraitFeature, error)
}
type PortraitLookup func(string) (map[string]PortraitFeature, error)

// PortraitGuide 按显示方向归一化。头部缺失时不估算纵向距离。
type PortraitGuide struct {
	Scale     string         `json:"scale,omitempty"`
	Source    string         `json:"source,omitempty"`
	Patterns  []string       `json:"patterns,omitempty"`
	Scenic    *PortraitGuide `json:"scenic,omitempty"`
	Layout    string         `json:"layout"`
	Lesson    string         `json:"lesson,omitempty"`
	Body      OutlineGuide   `json:"body"`
	Axis      *OutlineGuide  `json:"axis,omitempty"`
	Head      *FramingPoint  `json:"head,omitempty"`
	Eyes      bool           `json:"eyes,omitempty"`
	Target    FramingPoint   `json:"target"`
	Reference FramingPoint   `json:"reference"`
	Point     bool           `json:"point,omitempty"`
	Aligned   bool           `json:"aligned,omitempty"`
}
