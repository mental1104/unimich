package main

import (
	"path"
	"strings"
)

// 只投影摄影参数，不透传 EXIF 中的坐标、描述、内部字段或关联人物。
type photoExif struct {
	Make        string   `json:"make,omitempty"`
	Model       string   `json:"model,omitempty"`
	Lens        string   `json:"lensModel,omitempty"`
	FocalLength *float64 `json:"focalLength,omitempty"`
	FNumber     *float64 `json:"fNumber,omitempty"`
	Exposure    string   `json:"exposureTime,omitempty"`
	ISO         *int     `json:"iso,omitempty"`
	Rating      *int     `json:"rating,omitempty"`
	Original    string   `json:"dateTimeOriginal,omitempty"`
	Modified    string   `json:"modifyDate,omitempty"`
	TimeZone    string   `json:"timeZone,omitempty"`
	Width       *int     `json:"exifImageWidth,omitempty"`
	Height      *int     `json:"exifImageHeight,omitempty"`
	Orientation string   `json:"orientation,omitempty"`
	Projection  string   `json:"projectionType,omitempty"`
	City        string   `json:"city,omitempty"`
	State       string   `json:"state,omitempty"`
	Country     string   `json:"country,omitempty"`
	Size        *int64   `json:"fileSizeInByte,omitempty"`
}

func (a *asset) addDetails(name, mime string, duration *int64, exif *photoExif) {
	if name != "" {
		a.Name = path.Base(strings.ReplaceAll(name, "\\", "/"))
		a.Extension = strings.ToLower(strings.TrimPrefix(path.Ext(a.Name), "."))
	}
	a.MIME = mime
	a.Duration = duration
	a.Exif = exif
	if exif != nil {
		a.Size = exif.Size
	}
}
