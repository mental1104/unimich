package ports

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/color"
	"image/png"
	"slices"
)

type PhotoReviewIndex interface {
	ReviewCandidates(ctx context.Context, owner string, q ReviewQuery, take int) ([]ReviewEntry, error)
	ReadReview(ctx context.Context, owner, id, version string) (ReviewEntry, error)
	SaveChoice(ctx context.Context, owner, id, version string, choice *ReviewChoice) error
}

type ReviewQuery struct {
	Filter        string
	Offset, Limit int
}

type ReviewPage struct {
	Items      []ReviewEntry `json:"items"`
	NextOffset *int          `json:"nextOffset"`
}

type ReviewEntry struct {
	ID      string        `json:"id"`
	Version string        `json:"version"`
	Review  PhotoReview   `json:"review"`
	Choice  *ReviewChoice `json:"choice"`
	Scene   string        `json:"scene,omitempty"`
}

type ReviewCorrection struct {
	Version string
	Choice  *ReviewChoice
}

type ReviewChoice struct {
	Role   string         `json:"role"`
	Points []FramingPoint `json:"points"`
}

type PhotoReview struct {
	Role      string         `json:"role"`
	Light     string         `json:"light"`
	A50       float64        `json:"a50"`
	Vertical  int            `json:"vertical"`
	Bands     []float64      `json:"bands"`
	Spots     []ReviewSpot   `json:"spots"`
	Objects   []ReviewObject `json:"objects"`
	Picks     []int          `json:"picks"`
	Heat      string         `json:"heat,omitempty"`
	Truncated bool           `json:"truncated"`
}

func (r PhotoReview) Summary() PhotoReview {
	r.Heat = ""
	r.Objects = slices.Clone(r.Objects)
	for i := range r.Objects {
		r.Objects[i].Outline = nil
	}
	return r
}

type ReviewSpot struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Mass float64 `json:"mass"`
}

type ReviewObject struct {
	ClassID int            `json:"classId"`
	Score   float64        `json:"score"`
	X       float64        `json:"x"`
	Y       float64        `json:"y"`
	Area    float64        `json:"area"`
	Density float64        `json:"density"`
	Delta   *float64       `json:"delta"`
	Outline []FramingPoint `json:"outline,omitempty"`
}

func ReviewRole(v string) bool {
	return v == "single" || v == "group" || v == "overall" || v == "uncertain"
}

func ReviewLight(v string) bool {
	return v == "bright" || v == "dark" || v == "balanced" || v == "layered"
}

func normalized(x, y float64) bool {
	return x >= 0 && x <= 1 && y >= 0 && y <= 1
}

func (c ReviewChoice) Valid() bool {
	n := len(c.Points)
	if !ReviewRole(c.Role) || c.Points == nil || (c.Role == "single" && n != 1) ||
		(c.Role == "group" && (n < 2 || n > 8)) || ((c.Role == "overall" || c.Role == "uncertain") && n != 0) {
		return false
	}
	for _, p := range c.Points {
		if !normalized(p.X, p.Y) {
			return false
		}
	}
	return true
}

const PhotoReviewMaxBytes = 30 * 1024

// 导出和读取共用一份快照契约。先检查尺寸再解码，禁止把任意图片当作热图透传。
func ValidatePhotoReview(r *PhotoReview, detail bool) bool {
	if r == nil || !ReviewRole(r.Role) || !ReviewLight(r.Light) ||
		r.A50 < 0 || r.A50 > 100 || r.Vertical < 0 || r.Vertical > 64 ||
		len(r.Bands) != 3 || r.Spots == nil || len(r.Spots) > 5 ||
		r.Objects == nil || len(r.Objects) > 8 || r.Picks == nil || len(r.Picks) > len(r.Objects) ||
		len(r.Heat) > PhotoReviewMaxBytes || detail != (r.Heat != "") {
		return false
	}
	for _, b := range r.Bands {
		if b < 0 || b > 100 {
			return false
		}
	}
	for _, s := range r.Spots {
		if !normalized(s.X, s.Y) || s.Mass < 0 || s.Mass > 100 {
			return false
		}
	}
	for _, o := range r.Objects {
		if o.ClassID < 0 || o.ClassID > 79 || !normalized(o.X, o.Y) || o.Score < 0 || o.Score > 1 ||
			o.Area < 0 || o.Area > 100 || o.Density < 0 || o.Density > 10000 ||
			(o.Delta != nil && (*o.Delta < -100 || *o.Delta > 100)) ||
			(o.Outline != nil && (!detail || len(o.Outline) < 3 || len(o.Outline) > 32)) {
			return false
		}
		for _, p := range o.Outline {
			if !normalized(p.X, p.Y) {
				return false
			}
		}
	}
	var used [8]bool
	for _, i := range r.Picks {
		if i < 0 || i >= len(r.Objects) || used[i] {
			return false
		}
		used[i] = true
	}
	if detail {
		b, err := base64.StdEncoding.Strict().DecodeString(r.Heat)
		if err != nil {
			return false
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil || cfg.Width != 64 || cfg.Height != 64 || cfg.ColorModel != color.GrayModel {
			return false
		}
		if _, err := png.Decode(bytes.NewReader(b)); err != nil {
			return false
		}
	}
	raw, err := json.Marshal(r)
	return err == nil && len(raw) <= PhotoReviewMaxBytes
}
