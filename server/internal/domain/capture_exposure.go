package domain

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// 曝光时间以秒或分数秒保存。只接受十进制数，避免把零分母或带单位的脏数据当作拍摄依据。
var exposureSeconds = regexp.MustCompile(`^([0-9]+([.][0-9]+)?|[.][0-9]+)(/([0-9]+([.][0-9]+)?|[.][0-9]+))?$`)

// HasCaptureExposure 同时用于摄影索引和读取时的资格检查。机型、文件名、GPS 不代替拍摄参数。
func HasCaptureExposure(aperture, shutter string) bool {
	f, err := strconv.ParseFloat(aperture, 64)
	if err != nil || !(f > 0) || math.IsInf(f, 0) {
		return false
	}
	shutter = strings.TrimSpace(shutter)
	if !exposureSeconds.MatchString(shutter) {
		return false
	}
	num, den, fraction := strings.Cut(shutter, "/")
	seconds, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return false
	}
	if fraction {
		d, err := strconv.ParseFloat(den, 64)
		if err != nil || d == 0 {
			return false
		}
		seconds /= d
	}
	return seconds > 0 && !math.IsInf(seconds, 0)
}
