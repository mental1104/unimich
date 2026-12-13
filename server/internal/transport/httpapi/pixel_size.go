package httpapi

import (
	"encoding/json"
	"regexp"
)

// 同一组内的宽高不能交叉匹配。rotate 表示也接受交换宽高，窄长竖图用于保留历史截图的范围。
var pixelSizePattern = regexp.MustCompile(`^[1-9][0-9]{0,5}x[1-9][0-9]{0,5}(:rotate)?$`)

func validPixelSizes(raw json.RawMessage) bool {
	var sizes []string
	if json.Unmarshal(raw, &sizes) != nil || len(sizes) == 0 || len(sizes) > 32 {
		return false
	}
	for _, size := range sizes {
		if size != "tall-portrait" && !pixelSizePattern.MatchString(size) {
			return false
		}
	}
	return true
}
