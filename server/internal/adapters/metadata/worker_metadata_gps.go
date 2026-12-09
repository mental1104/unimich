package metadata

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var workerMetadataGPSParts = regexp.MustCompile(`[+-]?(?:\d+(?:\.\d*)?|\.\d+)`)

// workerMetadataGPSPair 读取ExifTool数值GPSPosition/GeolocationPosition，不按宿主地区小数格式解析。
func workerMetadataGPSPair(v any) (float64, float64, bool) {
	s, ok := v.(string)
	if !ok {
		return 0, 0, false
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	if len(parts) < 2 {
		return 0, 0, false
	}
	lat, e1 := strconv.ParseFloat(parts[0], 64)
	lon, e2 := strconv.ParseFloat(parts[1], 64)
	return lat, lon, e1 == nil && e2 == nil
}

// workerMetadataGPSCoordinate 接受原数值协议以及ExifTool可打印的DD/DM/DMS；方向或负号决定符号，统一六位小数。
func workerMetadataGPSCoordinate(v any) float64 {
	if number, ok := v.(float64); ok {
		return number
	}
	text, ok := v.(string)
	if !ok || workerMetadataTrim(text) == "" {
		return math.NaN()
	}
	if value, e := strconv.ParseFloat(workerMetadataTrim(text), 64); e == nil {
		return value
	}
	parts := workerMetadataGPSParts.FindAllString(text, -1)
	if len(parts) == 0 || len(parts) > 3 {
		return math.NaN()
	}
	values := make([]float64, len(parts))
	for i, p := range parts {
		value, e := strconv.ParseFloat(p, 64)
		if e != nil {
			return math.NaN()
		}
		values[i] = value
	}
	if len(values) > 1 && values[1] >= 60 || len(values) > 2 && values[2] >= 60 {
		return math.NaN()
	}
	value := math.Abs(values[0])
	if len(values) > 1 {
		value += values[1] / 60
	}
	if len(values) > 2 {
		value += values[2] / 3600
	}
	upper := strings.ToUpper(workerMetadataTrim(text))
	if values[0] < 0 || strings.HasSuffix(upper, "S") || strings.HasSuffix(upper, "W") {
		value = -value
	}
	return math.Floor(value*1e6+0.5) / 1e6
}

// workerMetadataGPSDistance 为原GeolocationDistance符号校验计算同半径haversine距离（千米）。
func workerMetadataGPSDistance(a, b, c, d float64) float64 {
	rad := math.Pi / 180
	lat := math.Sin((c - a) * rad / 2)
	lon := math.Sin((d - b) * rad / 2)
	h := lat*lat + math.Cos(a*rad)*math.Cos(c*rad)*lon*lon
	return 2 * 6371 * math.Atan2(math.Sqrt(h), math.Sqrt(1-h))
}

// workerMetadataNormalizeGPS 在tags上保留原缺失/无效/方向纠正与geolocation符号校验；返回警告和是否可用于地理时区。
func workerMetadataNormalizeGPS(tags map[string]any) ([]string, bool) {
	warnings := []string{}
	lat, lon := workerMetadataGPSCoordinate(tags["GPSLatitude"]), workerMetadataGPSCoordinate(tags["GPSLongitude"])
	if math.IsNaN(lat) || math.IsNaN(lon) {
		fallbackLat, fallbackLon, ok := workerMetadataGPSPair(tags["GPSPosition"])
		if ok {
			if math.IsNaN(lat) {
				lat = fallbackLat
			}
			if math.IsNaN(lon) {
				lon = fallbackLon
			}
		}
	}
	if math.IsNaN(lat) || math.IsNaN(lon) {
		return warnings, false
	}
	invalid := false
	if lat == 0 && lon == 0 {
		warnings = append(warnings, "Ignoring zero coordinates from GPSLatitude/GPSLongitude")
		invalid = true
	}
	// process沿原顺序先修引用再校验范围；正向引用不把已有负坐标改为正数。
	process := func(value float64, axis, pos, neg string, max float64) (float64, string) {
		raw := tags["GPS"+axis+"Ref"]
		text := workerMetadataTrim(workerMetadataTagString(raw))
		ref := ""
		if len(text) > 0 {
			ref = strings.ToUpper(text[:1])
		}
		if text != "" && ref != pos && ref != neg {
			encoded, _ := json.Marshal(raw)
			warnings = append(warnings, fmt.Sprintf("Invalid GPS%sRef: %s.", axis, encoded))
			if value < 0 {
				ref = neg
			} else {
				ref = pos
			}
		}
		if math.Abs(value) > max {
			warnings = append(warnings, fmt.Sprintf("Invalid GPS%s: %v is out of range", axis, value))
			invalid = true
			return value, ref
		}
		if ref == neg {
			value = -math.Abs(value)
		}
		expected := pos
		if value < 0 {
			expected = neg
		}
		if text != "" && ref != expected {
			warnings = append(warnings, fmt.Sprintf("Corrected GPS%sRef to %s to match coordinate sign", axis, expected))
		}
		return math.Floor(value*1e6+0.5) / 1e6, expected
	}
	var latRef, lonRef string
	if !invalid {
		lat, latRef = process(lat, "Latitude", "N", "S", 90)
		lon, lonRef = process(lon, "Longitude", "E", "W", 180)
	}
	if invalid {
		for key := range tags {
			if strings.HasPrefix(key, "GPS") || strings.HasPrefix(key, "Geolocation") {
				delete(tags, key)
			}
		}
		return warnings, false
	}
	geoLat, geoLon, ok := workerMetadataGPSPair(tags["GeolocationPosition"])
	distance := workerMetadataTagNumber(tags["GeolocationDistance"])
	if ok && !math.IsNaN(distance) {
		type match struct{ a, b, lat, lon float64 }
		matches := []match{}
		for _, signs := range [][2]float64{{1, 1}, {-1, 1}, {1, -1}, {-1, -1}} {
			a, b := lat*signs[0], lon*signs[1]
			if math.Abs(workerMetadataGPSDistance(a, b, geoLat, geoLon)-distance) <= 0.035 {
				matches = append(matches, match{signs[0], signs[1], a, b})
			}
		}
		same := len(matches) > 0
		for _, m := range matches {
			if workerMetadataGPSDistance(m.lat, m.lon, matches[0].lat, matches[0].lon) > 0.035 {
				same = false
			}
		}
		if same {
			if matches[0].a == -1 {
				lat = -lat
				if lat < 0 {
					latRef = "S"
				} else {
					latRef = "N"
				}
				warnings = append(warnings, "Corrected GPSLatitude sign based on GeolocationPosition")
				if workerMetadataTagString(tags["GPSLatitudeRef"]) != "" {
					warnings = append(warnings, "Corrected GPSLatitudeRef to "+latRef+" based on GeolocationPosition")
				}
			}
			if matches[0].b == -1 {
				lon = -lon
				if lon < 0 {
					lonRef = "W"
				} else {
					lonRef = "E"
				}
				warnings = append(warnings, "Corrected GPSLongitude sign based on GeolocationPosition")
				if workerMetadataTagString(tags["GPSLongitudeRef"]) != "" {
					warnings = append(warnings, "Corrected GPSLongitudeRef to "+lonRef+" based on GeolocationPosition")
				}
			}
		}
	}
	tags["GPSLatitude"], tags["GPSLongitude"], tags["GPSLatitudeRef"], tags["GPSLongitudeRef"] = lat, lon, latRef, lonRef
	return warnings, true
}
