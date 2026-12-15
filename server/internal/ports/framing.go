package ports

import (
	"context"
	"time"
)

// FramingAssets 只为当前可见的本人时间线照片返回版本。快照不授予读取权限。
type FramingAssets interface {
	FramingVersions(ctx context.Context, owner string, ids []string) (map[string]string, error)
}

type FramingIndex interface {
	PhotographyProgress(context.Context) PhotographyProgress
	PhotoReviewIndex
	Candidates(ctx context.Context, owner string, query FramingQuery, take int) ([]FramingEntry, error)
	Read(ctx context.Context, owner, id, version string) (FramingEntry, error)
	ReadBatch(ctx context.Context, owner string, keys []FramingKey) ([]FramingEntry, error)
	Save(ctx context.Context, owner, id, version string, correction FramingCorrection) error
}

type FramingKey struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type FramingQuery struct {
	Topic, Mode   string
	Offset, Limit int
}

type FramingPage struct {
	Items      []FramingEntry `json:"items"`
	NextOffset *int           `json:"nextOffset"`
}

type FramingEntry struct {
	PortraitGuide *PortraitGuide   `json:"portraitGuide,omitempty"`
	ID            string           `json:"id"`
	Version       string           `json:"version"`
	Snow          float64          `json:"snow"`
	Portrait      float64          `json:"portrait"`
	Analysis      *FramingAnalysis `json:"analysis,omitempty"`
	SnowLabel     string           `json:"snowLabel,omitempty"`
	PortraitLabel string           `json:"portraitLabel,omitempty"`
	Manual        *FramingPoint    `json:"manual,omitempty"`
}

type FramingPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type FramingAnalysis struct {
	Width  int              `json:"width"`
	Height int              `json:"height"`
	Points []FramingSubject `json:"points"`
}

type FramingSubject struct {
	FramingPoint
	Kind       string  `json:"kind"`
	Confidence float64 `json:"confidence"`
	Box        *struct {
		FramingPoint
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"box,omitempty"`
}

// ManualSet 配合 nil 清除人工点，省略 manual 则保留；标签独立于人工点。
type FramingCorrection struct {
	Topic, Label, Version string
	ManualSet             bool
	Manual                *FramingPoint
}

// PhotographyProgress 是单账号工作集的汇总，不暴露资产、路径或账号标识。
type PhotographyProgress struct {
	Available   bool      `json:"available"`
	Phase       string    `json:"phase"`
	Device      string    `json:"device"`
	GeneratedAt time.Time `json:"generatedAt"`
	Total       int       `json:"total"`
	Completed   int       `json:"completed"`
	Deferred    int       `json:"deferred"`
	Failed      int       `json:"failed"`
	BatchSize   int       `json:"batchSize"`
	BatchDone   int       `json:"batchDone"`
}

func (p PhotographyProgress) Valid() bool {
	switch p.Phase {
	case "running", "publishing", "idle", "error":
	default:
		return false
	}
	switch p.Device {
	case "nas", "mac", "cuda", "cpu":
	default:
		return false
	}
	return p.Available && !p.GeneratedAt.IsZero() && p.Total >= 0 && p.Total <= 1<<30 && p.Completed >= 0 && p.Completed <= p.Total && p.Deferred >= 0 && p.Deferred <= p.Total-p.Completed && p.Failed >= 0 && p.Failed <= p.Total-p.Completed-p.Deferred && p.BatchDone >= 0 && p.BatchDone <= p.BatchSize && p.BatchSize <= p.Total
}
