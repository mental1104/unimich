package ports

import "context"

type Camera struct {
	Model   string   `json:"model"`
	Name    string   `json:"name,omitempty"`
	Format  string   `json:"format,omitempty"`
	From    string   `json:"from,omitempty"`
	To      string   `json:"to,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

type Gear struct {
	Revision string   `json:"revision"`
	Cameras  []Camera `json:"cameras"`
}

type GearStore interface {
	Gear(context.Context, string) (Gear, error)
	ReplaceGear(context.Context, string, string, Gear) (bool, error)
}

type CameraCandidate struct {
	Model  string   `json:"model"`
	First  string   `json:"first"`
	Last   string   `json:"last"`
	Count  int      `json:"count"`
	Lenses []string `json:"lenses"`
}

type PhotoCounts struct {
	Total     int `json:"total"`
	Favorites int `json:"favorites"`
	Rated     int `json:"rated"`
	High      int `json:"high"`
}
type GearYear struct {
	Days map[string]bool                   `json:"days"`
	Rows map[string]map[string]PhotoCounts `json:"rows"`
}
type CameraReport struct {
	Years map[string]*GearYear `json:"years"`
}
type GearReport struct {
	Revision string                   `json:"revision"`
	Stamps   map[string]string        `json:"stamps"`
	Reports  map[string]*CameraReport `json:"reports"`
}
type ReportSource interface {
	ResearchStamps(context.Context, string, []string) (map[string]string, error)
	RegisteredOwners(context.Context) ([]string, error)
}
type ReportStore interface {
	ResearchRevision() string
	ReadReport(string) (GearReport, error)
	PublishReport(string, GearReport) error
}
