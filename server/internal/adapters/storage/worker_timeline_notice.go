package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"regexp"
	"sort"
	"strings"

	"github.com/mental1104/immich/server/internal/history"
)

// QuickOriginalDate 只核验新增普通照片。带 XMP、IPTC、多图或注释字段的输入走完整检查。
func (s *WorkerTimelineFiles) QuickOriginalDate(ctx context.Context, path string) string {
	if !history.ImagePath(path) {
		return ""
	}
	before, err := s.WorkerTimelineSignature(ctx, path)
	if err != nil {
		return ""
	}
	data, err := history.Prefix(path)
	if err != nil {
		return ""
	}
	header, _, _ := bytes.Cut(data, []byte{0xff, 0xda})
	for _, marker := range []string{"http://ns.adobe.com/", "Photoshop 3.0", "MPF\x00", "\x92\x86", "\x86\x92", "iTXt", "zTXt"} {
		if bytes.Contains(header, []byte(marker)) {
			return ""
		}
	}
	d, _, ok := history.ExivDate(ctx, "/usr/local/bin/exiv2", "", data, false)
	if !ok {
		return ""
	}
	if after, err := s.WorkerTimelineSignature(ctx, path); err != nil || after != before {
		return ""
	}
	return d
}

// 同名 Warning 在标准 JSON 中可能折叠。逐项核验，不允许将只读例外用于写回。
func (s *WorkerTimelineFiles) dateNotices(ctx context.Context, path, date string) []string {
	cmd := exec.CommandContext(ctx, s.binary, "-config", "", "-a", "-G0:1:4", "-j", "-s", "-n", "-Warning", "-Error", "-EXIF:DateTimeOriginal", "-FileType", "-MakerNotes", "--", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	var rows []map[string]any
	if err != nil || stderr.Len() > 0 || json.Unmarshal(raw, &rows) != nil || len(rows) != 1 {
		return nil
	}
	var warnings []string
	dates := 0
	checkMaker, rebuildWarning := false, false
	for k, v := range rows[0] {
		text, _ := v.(string)
		switch {
		case strings.HasSuffix(k, ":Error"):
			return nil
		case strings.HasSuffix(k, ":Warning"):
			if text == "Error rebuilding maker notes (may be corrupt)" {
				rebuildWarning = true
			} else if timelineMakerNotice.MatchString(text) {
				checkMaker = true
			} else if !NonDateWarning(text) && !timelineOffsetNotice.MatchString(text) {
				return nil
			}
			warnings = append(warnings, text)
		case strings.HasPrefix(k, "EXIF:ExifIFD:") && strings.HasSuffix(k, ":DateTimeOriginal"):
			if text != date {
				return nil
			}
			dates++
		}
	}
	if dates != 1 || (rebuildWarning && !checkMaker) {
		return nil
	}
	if checkMaker {
		data, err := history.Prefix(path)
		if err != nil {
			return nil
		}
		other, _, ok := history.ExivDate(ctx, "/usr/local/bin/exiv2", "", data, false)
		if !ok || other != date {
			return nil
		}
	}
	sort.Strings(warnings)
	return warnings
}

// NonDateWarning 仅涉及其他字段的读取提示；结构损坏或未知警告仍阻止自动确认。
func NonDateWarning(w string) bool {
	switch w {
	case timelineMicrosoftWarning, "IPTCDigest is not current. XMP may be out of sync", "Invalid EXIF text encoding for UserComment", "Bad offset for MPF0 MPImageList", "[minor] Use ExtractEmbedded option to extract timed metadata from Insta360 trailer", "[Minor] Not decoding some large array(s). Ignore minor errors to decode [x4]", "[minor] Suspicious MakerNotes offset for LivePhotoVideoIndex", "[minor] Suspicious MakerNotes offset for tag 0x0025", "[minor] Possibly incorrect maker notes offsets (fix by -346?)":
		return true
	}
	return false
}

// 只读提示仍须由应用层核对手机时间、图库和 EXIF。
var timelineOffsetNotice = regexp.MustCompile(`^\[minor\] Possibly incorrect maker notes offsets \(fix by [+-]?[0-9]+\?\)$`)

// 仅对厂商私有目录的这两类提示增加第二个解析器的独立核验。
var timelineMakerNotice = regexp.MustCompile(`^\[minor\] (Bad MakerNotes directory|Bad format \([0-9]+\) for MakerNotes entry [0-9]+)$`)
