package postgres

import (
	"bytes"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"math"
	"path"
	"regexp"
	"strings"
	"time"
)

type photo = sqlcgen.PhotoPairRowsRow

var rawExt = regexp.MustCompile(`(?i)\.(nef|nrw|dng|arw|cr[23w]|raf|rw2|orf|pef|srw|3fr|iiq|rwl|raw)$`)
var exportSuffix = regexp.MustCompile(`(?i)(?:[ _-](?:edit(?:ed)?|export|processed|enhanced|lightroom|final|修图|已编辑|导出)(?:[ _-]?\d+)?)+$`)

func textValue(p *string) string {
	if p == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*p))
}
func stem(p photo) string {
	return strings.ToLower(strings.TrimSuffix(p.OriginalFileName, path.Ext(p.OriginalFileName)))
}
func rootName(p photo) string { return exportSuffix.ReplaceAllString(stem(p), "") }
func scopeEqual(a, b photo) bool {
	return a.Visibility == b.Visibility && a.IsExternal == b.IsExternal && textValue(a.LibraryId) == textValue(b.LibraryId)
}
func different(a, b *string) bool {
	return textValue(a) != "" && textValue(b) != "" && textValue(a) != textValue(b)
}

// comparePair 的空结果表示拒绝，review 只允许人工判断，visual 必须再验证预览图。
// 缺失字段不算相同。时间只用来找候选，同秒、同设备和相同参数都不能排除连拍。
func comparePair(a, b photo) string {
	if a.ID == b.ID || !scopeEqual(a, b) || (a.StackId != nil && b.StackId != nil) {
		return ""
	}
	if len(a.FileSHA256) == 32 && bytes.Equal(a.FileSHA256, b.FileSHA256) {
		return ""
	}
	if different(a.LivePhotoCID, b.LivePhotoCID) || different(a.LivePhotoVideoId, b.LivePhotoVideoId) || different(a.Make, b.Make) || different(a.Model, b.Model) {
		return ""
	}
	ra, rb := rawExt.MatchString(a.OriginalFileName), rawExt.MatchString(b.OriginalFileName)
	if ra && rb {
		return ""
	}
	name := stem(a) == stem(b) && stem(a) != ""
	nearby := name && strings.EqualFold(path.Dir(a.OriginalPath), path.Dir(b.OriginalPath))
	export := rootName(a) != "" && rootName(a) == rootName(b) && !name
	camera := textValue(a.Model) != "" && textValue(a.Model) == textValue(b.Model)
	timed := a.DateTimeOriginal != nil && b.DateTimeOriginal != nil
	exact := timed && a.DateTimeOriginal.Equal(*b.DateTimeOriginal)
	precise := exact && a.DateTimeOriginal.Nanosecond() != 0
	if timed && !exact && a.DateTimeOriginal.Sub(*b.DateTimeOriginal).Abs() > 2*time.Second {
		return ""
	}
	if !nearby && !export && !exact && !(camera && timed && ra != rb) {
		return ""
	}
	evidence := 0
	conflict := different(a.LensModel, b.LensModel) || different(a.ExposureTime, b.ExposureTime)
	for _, pair := range [][2]*float64{{a.FNumber, b.FNumber}, {a.FocalLength, b.FocalLength}} {
		if pair[0] != nil && pair[1] != nil && *pair[0] > 0 && *pair[1] > 0 {
			evidence++
			if math.Abs(*pair[0]-*pair[1]) > 0.001 {
				conflict = true
			}
		}
	}
	if a.Iso != nil && b.Iso != nil && *a.Iso > 0 && *b.Iso > 0 {
		evidence++
		conflict = conflict || *a.Iso != *b.Iso
	}
	if textValue(a.ExposureTime) != "" && textValue(b.ExposureTime) != "" {
		evidence++
	}
	if textValue(a.LensModel) != "" && textValue(b.LensModel) != "" {
		evidence++
	}
	if ra != rb {
		if conflict {
			return "review"
		}
		if nearby && ((camera && (exact || (!timed && evidence >= 2))) || (exact && evidence >= 2)) {
			return "raw"
		}
		if camera && timed && (name || exact || evidence >= 2) {
			return "visual"
		}
		return "review"
	}
	// 无镜头的截图需文件来源线索；异名同格式的连拍只供人工比较。
	if !name && !export && (!camera || !precise || evidence < 2) {
		if exact && len(a.Thumbhash) > 0 && bytes.Equal(a.Thumbhash, b.Thumbhash) {
			return "review"
		}
		return ""
	}
	if conflict || !exact || (!name && !export && strings.EqualFold(path.Ext(a.OriginalFileName), path.Ext(b.OriginalFileName))) {
		return "review"
	}
	return "visual"
}
