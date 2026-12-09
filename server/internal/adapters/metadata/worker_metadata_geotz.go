package metadata

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
)

// WorkerMetadataGeoTZ 使用原geo-tz冻结索引/边界文件；不以内置城市表替代边界，缓存按叶节点共享。
type WorkerMetadataGeoTZ struct {
	zones    []string
	lookup   map[string]json.RawMessage
	dataPath string
	mu       sync.RWMutex
	cache    map[int64][]workerMetadataGeoFeature
}

// workerMetadataGeoFeature 按原Feature顺序保留tzid与多边形；每个多边形首环是外边界，其余为孔洞。
type workerMetadataGeoFeature struct {
	zone     string
	polygons [][][][2]float64
}

// NewWorkerMetadataGeoTZ 读取indexPath并保留dataPath只读访问；调用方负责提供同版本的两个冻结数据文件。
func NewWorkerMetadataGeoTZ(indexPath, dataPath string) (*WorkerMetadataGeoTZ, error) {
	raw, e := os.ReadFile(indexPath)
	if e != nil {
		return nil, e
	}
	var index struct {
		Timezones []string                   `json:"timezones"`
		Lookup    map[string]json.RawMessage `json:"lookup"`
	}
	if e = json.Unmarshal(raw, &index); e != nil {
		return nil, e
	}
	if len(index.Timezones) == 0 || len(index.Lookup) == 0 {
		return nil, errors.New("invalid timezone index")
	}
	return &WorkerMetadataGeoTZ{zones: index.Timezones, lookup: index.Lookup, dataPath: dataPath, cache: map[int64][]workerMetadataGeoFeature{}}, nil
}

// workerMetadataOcean 返回原排序的海洋时区，边界同时返回相邻两项；原经度±180特殊顺序保持不变。
func workerMetadataOcean(lon float64) []string {
	if lon == 180 || lon == -180 {
		return []string{"Etc/GMT+12", "Etc/GMT-12"}
	}
	out := []string{}
	for offset := 12; offset >= -12; offset-- {
		left := float64(offset)*15 - 7.5
		right := float64(offset)*15 + 7.5
		if lon >= left && lon <= right {
			zone := "Etc/GMT"
			if offset > 0 {
				zone += fmt.Sprintf("-%d", offset)
			} else if offset < 0 {
				zone += fmt.Sprintf("+%d", -offset)
			}
			out = append(out, zone)
		}
	}
	return out
}

// FindWorkerMetadataZones 按原四叉树与边界顺序查lat/lon；非法坐标返回错误，南北极和海洋沿原特殊规则。
func (g *WorkerMetadataGeoTZ) FindWorkerMetadataZones(lat, lon float64) ([]string, error) {
	if math.IsNaN(lat) || lat > 90 || lat < -90 {
		return nil, fmt.Errorf("Invalid latitude: %v", lat)
	}
	if math.IsNaN(lon) || lon > 180 || lon < -180 {
		return nil, fmt.Errorf("Invalid longitude: %v", lon)
	}
	if lat == 90 {
		out := []string{}
		for i := 12; i >= -12; i-- {
			out = append(out, workerMetadataOcean(math.Min(179, float64(i)*15))[0])
		}
		return out, nil
	}
	originalLon := lon
	lat = math.Max(-89.9999, math.Min(89.9999, lat))
	lon = math.Max(-179.9999, math.Min(179.9999, lon))
	top, bottom, left, right, midLat, midLon := 89.9999, -89.9999, -179.9999, 179.9999, 0.0, 0.0
	node := g.lookup
	for depth := 0; depth < 64; depth++ {
		key := ""
		switch {
		case lat >= midLat && lon >= midLon:
			key = "a"
			bottom = midLat
			left = midLon
		case lat >= midLat && lon < midLon:
			key = "b"
			bottom = midLat
			right = midLon
		case lat < midLat && lon < midLon:
			key = "c"
			top = midLat
			right = midLon
		default:
			key = "d"
			top = midLat
			left = midLon
		}
		raw, ok := node[key]
		if !ok {
			return workerMetadataOcean(originalLon), nil
		}
		if len(raw) > 0 && raw[0] == '[' {
			var indices []int
			if e := json.Unmarshal(raw, &indices); e != nil {
				return nil, e
			}
			out := []string{}
			for _, index := range indices {
				if index < 0 || index >= len(g.zones) {
					return nil, errors.New("invalid timezone index reference")
				}
				out = append(out, g.zones[index])
			}
			return out, nil
		}
		var leaf struct {
			Pos *int64 `json:"pos"`
			Len int    `json:"len"`
		}
		if e := json.Unmarshal(raw, &leaf); e != nil {
			return nil, e
		}
		if leaf.Pos != nil && *leaf.Pos >= 0 && leaf.Len > 0 {
			features, e := g.features(*leaf.Pos, leaf.Len)
			if e != nil {
				return nil, e
			}
			out := []string{}
			for _, feature := range features {
				if workerMetadataGeoContains(feature.polygons, lon, lat) {
					out = append(out, feature.zone)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
			return workerMetadataOcean(originalLon), nil
		}
		node = nil
		if e := json.Unmarshal(raw, &node); e != nil {
			return nil, e
		}
		midLat = (top + bottom) / 2
		midLon = (left + right) / 2
	}
	return nil, errors.New("timezone index nesting exceeded")
}

// features 在pos读取length个字节并原生解码geobuf；缓存只存完整成功结果，不把损坏数据当海洋。
func (g *WorkerMetadataGeoTZ) features(pos int64, length int) ([]workerMetadataGeoFeature, error) {
	g.mu.RLock()
	features, ok := g.cache[pos]
	g.mu.RUnlock()
	if ok {
		return features, nil
	}
	file, e := os.Open(g.dataPath)
	if e != nil {
		return nil, e
	}
	defer file.Close()
	raw := make([]byte, length)
	if _, e = file.ReadAt(raw, pos); e != nil {
		return nil, e
	}
	decoder := workerMetadataGeoDecoder{dim: 2, scale: 1e6}
	features, e = decoder.decode(raw)
	if e != nil {
		return nil, e
	}
	g.mu.Lock()
	g.cache[pos] = features
	g.mu.Unlock()
	return features, nil
}

// workerMetadataPBFField 是经边界检查后的protobuf字段；bytes仅借用当前叶节点缓冲。
type workerMetadataPBFField struct {
	tag   int
	wire  int
	value uint64
	bytes []byte
}

// workerMetadataPBFFields 解码buf标准protobuf字段，不接受越界长度或未支持wire类型。
func workerMetadataPBFFields(buf []byte) ([]workerMetadataPBFField, error) {
	out := []workerMetadataPBFField{}
	for len(buf) > 0 {
		key, n := binary.Uvarint(buf)
		if n <= 0 {
			return nil, io.ErrUnexpectedEOF
		}
		buf = buf[n:]
		field := workerMetadataPBFField{tag: int(key >> 3), wire: int(key & 7)}
		switch field.wire {
		case 0:
			value, n := binary.Uvarint(buf)
			if n <= 0 {
				return nil, io.ErrUnexpectedEOF
			}
			field.value = value
			buf = buf[n:]
		case 2:
			length, n := binary.Uvarint(buf)
			if n <= 0 || length > uint64(len(buf)-n) {
				return nil, io.ErrUnexpectedEOF
			}
			field.bytes = buf[n : n+int(length)]
			buf = buf[n+int(length):]
		case 1:
			if len(buf) < 8 {
				return nil, io.ErrUnexpectedEOF
			}
			field.value = binary.LittleEndian.Uint64(buf)
			buf = buf[8:]
		case 5:
			if len(buf) < 4 {
				return nil, io.ErrUnexpectedEOF
			}
			field.value = uint64(binary.LittleEndian.Uint32(buf))
			buf = buf[4:]
		default:
			return nil, errors.New("unsupported timezone protobuf wire type")
		}
		out = append(out, field)
	}
	return out, nil
}

// workerMetadataGeoDecoder 复现geobuf2.0解码中所需的二维Polygon/MultiPolygon和properties，其他几何拒绝而非误判。
type workerMetadataGeoDecoder struct {
	keys   []string
	values []string
	dim    int
	scale  float64
}

// decode 在buf中按原顺序读取keys、precision及feature collection。
func (d *workerMetadataGeoDecoder) decode(buf []byte) ([]workerMetadataGeoFeature, error) {
	fields, e := workerMetadataPBFFields(buf)
	if e != nil {
		return nil, e
	}
	out := []workerMetadataGeoFeature{}
	for _, field := range fields {
		switch field.tag {
		case 1:
			d.keys = append(d.keys, string(field.bytes))
		case 2:
			d.dim = int(field.value)
		case 3:
			d.scale = math.Pow10(int(field.value))
		case 4:
			collection, e := workerMetadataPBFFields(field.bytes)
			if e != nil {
				return nil, e
			}
			for _, f := range collection {
				if f.tag == 1 {
					feature, e := d.feature(f.bytes)
					if e != nil {
						return nil, e
					}
					out = append(out, feature)
				}
			}
		}
	}
	return out, nil
}

// feature 解码单个buf中的几何与tzid索引值，顺序与上游geobuf一致。
func (d *workerMetadataGeoDecoder) feature(buf []byte) (workerMetadataGeoFeature, error) {
	out := workerMetadataGeoFeature{}
	fields, e := workerMetadataPBFFields(buf)
	if e != nil {
		return out, e
	}
	for _, f := range fields {
		switch f.tag {
		case 1:
			out.polygons, e = d.geometry(f.bytes)
			if e != nil {
				return out, e
			}
		case 13:
			values, e := workerMetadataPBFFields(f.bytes)
			if e != nil {
				return out, e
			}
			value := ""
			for _, v := range values {
				if v.tag == 1 {
					value = string(v.bytes)
				}
			}
			d.values = append(d.values, value)
		case 14:
			indices, e := workerMetadataGeoVarints(f.bytes)
			if e != nil {
				return out, e
			}
			if len(indices)%2 != 0 {
				return out, errors.New("invalid timezone properties")
			}
			for i := 0; i < len(indices); i += 2 {
				key, value := indices[i], indices[i+1]
				if key >= uint64(len(d.keys)) || value >= uint64(len(d.values)) {
					return out, errors.New("invalid timezone property reference")
				}
				if d.keys[key] == "tzid" {
					out.zone = d.values[value]
				}
			}
			d.values = nil
		}
	}
	if out.zone == "" {
		return out, errors.New("missing timezone identifier")
	}
	return out, nil
}

// workerMetadataGeoVarints 解码packed unsigned整数，失败不返回部分结果。
func workerMetadataGeoVarints(buf []byte) ([]uint64, error) {
	out := []uint64{}
	for len(buf) > 0 {
		v, n := binary.Uvarint(buf)
		if n <= 0 {
			return nil, io.ErrUnexpectedEOF
		}
		out = append(out, v)
		buf = buf[n:]
	}
	return out, nil
}

// geometry 根据geobuf长度表恢复增量坐标；每一环独立归零，补回原闭环首点。
func (d *workerMetadataGeoDecoder) geometry(buf []byte) ([][][][2]float64, error) {
	fields, e := workerMetadataPBFFields(buf)
	if e != nil {
		return nil, e
	}
	kind := uint64(0)
	var lengths, coords []uint64
	for _, f := range fields {
		switch f.tag {
		case 1:
			kind = f.value
		case 2:
			lengths, e = workerMetadataGeoVarints(f.bytes)
		case 3:
			coords, e = workerMetadataGeoVarints(f.bytes)
		}
		if e != nil {
			return nil, e
		}
	}
	if kind != 4 && kind != 5 {
		return nil, fmt.Errorf("unsupported timezone geometry %d", kind)
	}
	if d.dim < 2 {
		return nil, errors.New("invalid timezone coordinate dimensions")
	}
	pos := 0
	// ring闭包只按声明点数读取坐标；额外维度照样消费，避免后续环错位。
	ring := func(count int) ([][2]float64, error) {
		points := make([][2]float64, 0, count+1)
		prev := make([]int64, d.dim)
		for i := 0; i < count; i++ {
			var point [2]float64
			for axis := 0; axis < d.dim; axis++ {
				if pos >= len(coords) {
					return nil, io.ErrUnexpectedEOF
				}
				v := coords[pos]
				pos++
				prev[axis] += int64(v>>1) ^ -int64(v&1)
				if axis < 2 {
					point[axis] = float64(prev[axis]) / d.scale
				}
			}
			points = append(points, point)
		}
		if len(points) > 0 {
			points = append(points, points[0])
		}
		return points, nil
	}
	out := [][][][2]float64{}
	if len(lengths) == 0 {
		points, e := ring(len(coords) / d.dim)
		if e != nil {
			return nil, e
		}
		out = append(out, [][][2]float64{points})
	} else if kind == 4 {
		polygon := [][][2]float64{}
		for _, length := range lengths {
			points, e := ring(int(length))
			if e != nil {
				return nil, e
			}
			polygon = append(polygon, points)
		}
		out = append(out, polygon)
	} else {
		index := 1
		for p := 0; p < int(lengths[0]); p++ {
			if index >= len(lengths) {
				return nil, io.ErrUnexpectedEOF
			}
			rings := int(lengths[index])
			index++
			polygon := [][][2]float64{}
			for r := 0; r < rings; r++ {
				if index >= len(lengths) {
					return nil, io.ErrUnexpectedEOF
				}
				points, e := ring(int(lengths[index]))
				index++
				if e != nil {
					return nil, e
				}
				polygon = append(polygon, points)
			}
			out = append(out, polygon)
		}
	}
	if pos != len(coords) {
		return nil, errors.New("unconsumed timezone coordinates")
	}
	return out, nil
}

// workerMetadataGeoRing 返回点在环内及边界信息；边界零叉积判定沿原Turf双精度语义。
func workerMetadataGeoRing(ring [][2]float64, x, y float64) (bool, bool) {
	inside := false
	for i, j := 0, len(ring)-1; i < len(ring); j, i = i, i+1 {
		a, b := ring[i], ring[j]
		if (y-a[1])*(b[0]-a[0]) == (x-a[0])*(b[1]-a[1]) && x >= math.Min(a[0], b[0]) && x <= math.Max(a[0], b[0]) && y >= math.Min(a[1], b[1]) && y <= math.Max(a[1], b[1]) {
			return true, true
		}
		if (a[1] > y) != (b[1] > y) && x < (b[0]-a[0])*(y-a[1])/(b[1]-a[1])+a[0] {
			inside = !inside
		}
	}
	return inside, false
}

// workerMetadataGeoContains 包含外边界和孔洞边界，排除孔洞内部，任一多边形命中即保留原feature。
func workerMetadataGeoContains(polygons [][][][2]float64, x, y float64) bool {
	for _, polygon := range polygons {
		if len(polygon) == 0 {
			continue
		}
		outer, boundary := workerMetadataGeoRing(polygon[0], x, y)
		if boundary {
			return true
		}
		if !outer {
			continue
		}
		excluded := false
		for _, hole := range polygon[1:] {
			inside, boundary := workerMetadataGeoRing(hole, x, y)
			if boundary {
				return true
			}
			if inside {
				excluded = true
				break
			}
		}
		if !excluded {
			return true
		}
	}
	return false
}
