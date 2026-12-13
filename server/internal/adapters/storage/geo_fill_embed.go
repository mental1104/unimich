package storage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// 仅将已授权暂存件的只读句柄交给固定工具。禁用本地配置，不传入图库路径和服务凭据。
func geoFillTool(ctx context.Context, tool string, file *os.File, args ...string) (*exec.Cmd, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/perl", append([]string{tool, "-config", ""}, args...)...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	cmd.Stdin = file
	return cmd, nil
}

type geoFillTags map[string]any

func readGeoFillTags(ctx context.Context, tool string, file *os.File, format string) (geoFillTags, error) {
	cmd, err := geoFillTool(ctx, tool, file, "-j", "-n", "-a", "-e", "-G1:4", "-FileType", "-GPSLatitude", "-GPSLongitude",
		"-GPSLatitudeRef", "-GPSLongitudeRef", "-GPSPosition", "-GPSCoordinates", "-MotionPhoto", "-MicroVideo",
		"-ContentIdentifier", "-Orientation", "-DateTimeOriginal", "-OffsetTimeOriginal", "-Error", "-Warning", "-")
	if err != nil {
		return nil, err
	}
	data, err := cmd.Output()
	var rows []geoFillTags
	if err != nil || json.Unmarshal(data, &rows) != nil || len(rows) != 1 || rows[0]["File:FileType"] != format {
		return nil, &domain.Fault{Kind: domain.Invalid, Message: "Cannot verify image metadata"}
	}
	for key := range rows[0] {
		switch key[strings.LastIndexByte(key, ':')+1:] {
		case "MotionPhoto", "MicroVideo", "ContentIdentifier", "Error", "Warning":
			return nil, &domain.Fault{Kind: domain.Invalid, Message: "Motion photo or ambiguous metadata cannot be embedded"}
		}
	}
	return rows[0], nil
}

func (t geoFillTags) hasGeoTag() bool {
	for key := range t {
		if strings.HasPrefix(key[strings.LastIndexByte(key, ':')+1:], "GPS") {
			return true
		}
	}
	return false
}

func geoFillAxis(value float64, positive, negative string) (string, string) {
	ref := positive
	if value < 0 {
		ref = negative
	}
	return strconv.FormatFloat(math.Abs(value), 'f', -1, 64), ref
}

func (s *MediaFiles) StageGeoFill(ctx context.Context, owner string, original domain.StagedMedia, latitude, longitude float64) (domain.StagedMedia, error) {
	return s.stageGeoFill(ctx, "/usr/local/lib/unimich-exiftool/exiftool", owner, original, latitude, longitude)
}

func (s *MediaFiles) stageGeoFill(ctx context.Context, tool, owner string, original domain.StagedMedia, latitude, longitude float64) (domain.StagedMedia, error) {
	var empty domain.StagedMedia
	src := original.Evidence
	if src == nil || src.Kind != string(domain.ContentImageBodyV1) || src.Fingerprint == "" ||
		!(math.Abs(latitude) <= 90 && math.Abs(longitude) <= 180) || latitude == 0 && longitude == 0 {
		return empty, &domain.Fault{Kind: domain.Invalid, Message: "Unsupported photo structure or invalid coordinates"}
	}
	path, err := s.relative(original)
	if err != nil {
		return empty, err
	}
	input, err := s.root.Open(path)
	if err != nil {
		return empty, err
	}
	defer input.Close()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	before, err := readGeoFillTags(ctx, tool, input, src.Format)
	if err != nil {
		return empty, err
	}
	if before.hasGeoTag() {
		return empty, &domain.Fault{Kind: domain.Conflict, Message: "Photo already contains location metadata"}
	}
	lat, ns := geoFillAxis(latitude, "N", "S")
	lon, ew := geoFillAxis(longitude, "E", "W")
	cmd, err := geoFillTool(ctx, tool, input, "-EXIF:GPSLatitude#="+lat, "-EXIF:GPSLatitudeRef="+ns,
		"-EXIF:GPSLongitude#="+lon, "-EXIF:GPSLongitudeRef="+ew, "-o", "-", "-")
	if err != nil {
		return empty, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return empty, err
	}
	if err = cmd.Start(); err != nil {
		return empty, err
	}
	// 直接流入新的暂存文件并重算完整摘要，不在原片或内容对象上运行写命令。
	next, stageErr := s.Stage(ctx, owner, original.Name, filepath.Ext(original.Name), "IMAGE", output)
	_ = output.Close()
	writeErr := cmd.Wait()
	if stageErr != nil {
		return empty, stageErr
	}
	keep := false
	defer func() {
		if !keep {
			_ = s.Discard(context.WithoutCancel(ctx), next)
		}
	}()
	if writeErr != nil {
		return empty, &domain.Fault{Kind: domain.Invalid, Message: "GPS write failed"}
	}
	dst := next.Evidence
	if dst == nil || dst.Kind != src.Kind || dst.Format != src.Format || dst.Fingerprint != src.Fingerprint || dst.MatchesFile(*src) {
		return empty, &domain.Fault{Kind: domain.Conflict, Message: "GPS write failed image-content verification"}
	}
	path, err = s.relative(next)
	if err != nil {
		return empty, err
	}
	result, err := s.root.Open(path)
	if err != nil {
		return empty, err
	}
	defer result.Close()
	after, err := readGeoFillTags(ctx, tool, result, src.Format)
	if err != nil {
		return empty, err
	}
	// EXIF 经纬度是非负有理数，必须同时核对南北、东西标记。容差仅用于度分秒回读。
	gotLat, hasLat := after["GPS:GPSLatitude"].(float64)
	gotLon, hasLon := after["GPS:GPSLongitude"].(float64)
	if !hasLat || !hasLon || math.Abs(gotLat-math.Abs(latitude)) > 1e-7 || math.Abs(gotLon-math.Abs(longitude)) > 1e-7 ||
		after["GPS:GPSLatitudeRef"] != ns || after["GPS:GPSLongitudeRef"] != ew {
		return empty, &domain.Fault{Kind: domain.Conflict, Message: "Embedded GPS verification failed"}
	}
	for _, key := range []string{"GPS:GPSLatitude", "GPS:GPSLongitude", "GPS:GPSLatitudeRef", "GPS:GPSLongitudeRef"} {
		delete(after, key)
	}
	if !reflect.DeepEqual(before, after) {
		return empty, errors.New("Original photo tags changed during GPS write")
	}
	keep = true
	return next, nil
}
