package ports

import "context"

// 主构图只保存分组和证据引用，不复制原图或掩码。
type PortraitFeature struct {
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
