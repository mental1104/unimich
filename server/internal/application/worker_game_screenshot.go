package application

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var sidecarScreenshotPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^(?:IMG_|Screenshot[-_]|[^/\\\r\n]+-)?(?:\d{1,19}_)?(\d{4})(\d{2})(\d{2})(\d{2})(\d{2})(\d{2})(?:_\d+)+(?: \(\d+\)| \d+)?-?\.(?:png|jpe?g)$`),
	regexp.MustCompile(`(?i)^(\d{4})(\d{2})(\d{2})(\d{2})(\d{2})(\d{2})(\d{2})-[a-f\d]{32}(?: \(\d+\))?\.(?:png|jpe?g)$`),
	regexp.MustCompile(`(?i)^.+ (\d{4})_(\d{1,2})_(\d{1,2}) (\d{1,2})_(\d{1,2})_(\d{1,2})(?: \(\d+\))?\.(?:png|jpe?g)$`),
	regexp.MustCompile(`(?i)^photomode_(\d{2})(\d{2})(19\d{2}|20\d{2}|2100)_(\d{2})(\d{2})(\d{2})(?:_\d+)?(?: \(\d+\))?\.(?:png|jpe?g)$`),
	regexp.MustCompile(`(?i)^(?:.+[ _-])?(\d{4})-(\d{2})-(\d{2})[ _T](\d{2})[-:]?(\d{2})[-:]?(\d{2})(?:\.(\d{3}))?(?:_[^/\\]+)?(?: \(\d+\))?\.(?:bmp|png|jpe?g)$`),
	regexp.MustCompile(`(?i)^(?:Screenshot|ScreenShot|ffxiv|IMG|photomode)[_-]?(\d{4})(\d{2})(\d{2})[_-](\d{2})(\d{2})(\d{2})(?:_\d+)?(?: \(\d+\))?\.(?:bmp|png|jpe?g)$`),
}
var sidecarNintendoMake = regexp.MustCompile(`(?i)^nintendo\b`)

// workerGameScreenshot 对 fileName 的 basename 保留原六种命名和合法日历校验，只返回是否需要保留日期锁。
// make/model 任一非空且不是 Nintendo 即拒绝；不猜测时区、不回退文件时间，也不修改输入。
func workerGameScreenshot(fileName string, makeName, model *string) bool {
	for _, camera := range []*string{makeName, model} {
		if camera != nil {
			// 精确采用 JS trim 空白集合：包括 BOM，不把 NEL 当作可忽略字符。
			value := strings.Trim(*camera, " \t\n\v\f\r\u00a0\ufeff\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000")
			if value != "" && !sidecarNintendoMake.MatchString(value) {
				return false
			}
		}
	}
	name := path.Base(fileName)
	for index, pattern := range sidecarScreenshotPatterns {
		m := pattern.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		fields := make([]int, 6)
		for i := range fields {
			fields[i], _ = strconv.Atoi(m[i+1])
		}
		if index == 3 {
			fields[0], fields[2] = fields[2], fields[0]
		}
		if fields[0] < 1970 || fields[0] > 2100 {
			return false
		}
		date := time.Date(fields[0], time.Month(fields[1]), fields[2], fields[3], fields[4], fields[5], 0, time.UTC)
		actual := []int{date.Year(), int(date.Month()), date.Day(), date.Hour(), date.Minute(), date.Second()}
		for i, value := range actual {
			if value != fields[i] {
				return false
			}
		}
		return true
	}
	return false
}
