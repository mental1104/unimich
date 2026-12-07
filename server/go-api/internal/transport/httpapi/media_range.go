package httpapi

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// mediaByteRange 保存已经裁剪到文件大小以内的闭区间，避免在发送层猜测无效输入。
type mediaByteRange struct{ start, end int64 }

// mediaRangeNumber 解析 value 的十进制非负位置，溢出饱和到文件系统最大范围；空值不是有效位置。
func mediaRangeNumber(value string) (int64, bool) {
	if value == "" {
		return 0, false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, e := strconv.ParseInt(value, 10, 64)
	if e != nil {
		return math.MaxInt64, true
	}
	return n, true
}

// compatibleMediaRange 将 header 转为原 send/range-parser 的单区间语义，size 为实际文件字节数。
// 语法无效或多个不相邻区间沿用完整响应；相邻区间合并；全部不可满足时保留 404 的发送层映射。
func compatibleMediaRange(header string, size int64) string {
	header = strings.TrimLeft(header, " ")
	if !strings.HasPrefix(header, "bytes=") {
		return ""
	}
	ranges := []mediaByteRange{}
	for _, part := range strings.Split(strings.TrimPrefix(header, "bytes="), ",") {
		dash := strings.IndexByte(part, '-')
		if dash < 0 {
			return ""
		}
		left, right := strings.TrimSpace(part[:dash]), strings.TrimSpace(part[dash+1:])
		start, startOK := mediaRangeNumber(left)
		end, endOK := mediaRangeNumber(right)
		if left == "" {
			if !endOK {
				return ""
			}
			start = size - end
			end = size - 1
			startOK = true
		} else if right == "" {
			end = size - 1
			endOK = true
		}
		if !startOK || !endOK {
			return ""
		}
		if end >= size {
			end = size - 1
		}
		if start < 0 || start > end {
			continue
		}
		ranges = append(ranges, mediaByteRange{start: start, end: end})
	}
	if len(ranges) == 0 {
		return "bytes=" + strconv.FormatInt(size, 10) + "-"
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].start < ranges[j].start })
	merged := ranges[0]
	for _, next := range ranges[1:] {
		if next.start > merged.end+1 {
			return ""
		}
		if next.end > merged.end {
			merged.end = next.end
		}
	}
	return "bytes=" + strconv.FormatInt(merged.start, 10) + "-" + strconv.FormatInt(merged.end, 10)
}
