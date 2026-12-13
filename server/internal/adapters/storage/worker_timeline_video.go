package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/history"
	"time"
)

// VideoOriginalDate 沿用签名检查。Mac 只返回有无有效电影创建时间，未命中时核验容器内的其他日期字段。
func (s *WorkerTimelineFiles) VideoOriginalDate(ctx context.Context, id, path string) (bool, error) {
	original, cleanup, err := s.ResolveWorkerContentOriginal(ctx, path)
	if err != nil {
		return false, err
	}
	present, readErr := s.readVideoDate(ctx, id, original)
	return present, errors.Join(readErr, cleanup())
}

func (s *WorkerTimelineFiles) readVideoDate(ctx context.Context, id, path string) (bool, error) {
	before, err := s.WorkerTimelineSignature(ctx, path)
	if err != nil {
		return false, err
	}
	header, _ := history.MovieHeader(path)
	result := history.Try(ctx, id, history.VideoDate, func() ([]byte, error) { return header, nil }, 1)
	present := len(result) == 1 && result[0] == 1
	if len(result) == 0 {
		present = history.MovieDate(header)
	}
	if !present {
		data, e := s.timelineTool(ctx, "-j", "-G1", "-s", "-api", "LargeFileSupport=1", "-CreateDate", "-CreationDate", "-ContentCreateDate", "-DateTimeOriginal", "-FileType", "-Warning", "-Error", "--", path)
		if e != nil {
			return false, errors.New("TIMELINE_VIDEO_READ_FAILED")
		}
		present, err = videoTags(data)
		if err != nil {
			return false, err
		}
	}
	after, e := s.WorkerTimelineSignature(ctx, path)
	if e != nil || before != after {
		return false, errors.New("TIMELINE_CONTENT_CHANGED")
	}
	return present, nil
}

func videoTags(data []byte) (bool, error) {
	var rows []map[string]any
	if json.Unmarshal(data, &rows) != nil || len(rows) != 1 || rows[0]["ExifTool:Error"] != nil || rows[0]["File:FileType"] == nil {
		return false, errors.New("TIMELINE_VIDEO_READ_FAILED")
	}
	for _, key := range []string{"Keys:CreationDate", "UserData:DateTimeOriginal", "ItemList:ContentCreateDate", "ExifIFD:DateTimeOriginal", "QuickTime:CreateDate", "XMP-exif:DateTimeOriginal"} {
		v, _ := rows[0][key].(string)
		if len(v) < 19 {
			continue
		}
		d, e := time.Parse("2006:01:02 15:04:05", v[:19])
		if e == nil && d.Unix() > 0 && !d.After(time.Now().Add(48*time.Hour)) {
			return true, nil
		}
	}
	if rows[0]["ExifTool:Warning"] != nil {
		return false, errors.New("TIMELINE_METADATA_WARNING")
	}
	return false, nil
}
