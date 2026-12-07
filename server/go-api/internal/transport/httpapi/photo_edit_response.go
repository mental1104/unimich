package httpapi

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"github.com/andybalholm/brotli"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// photoEncodingSpec 保存请求的一项编码及原quality/位置，不把不接受的编码变成406业务错误。
type photoEncodingSpec struct {
	name        string
	quality     float64
	order       int
	specificity int
	provided    int
}

var photoQualityPrefix = regexp.MustCompile(`^[+-]?(?:Infinity|(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?)`)

// photoEditEncoding 按冻结原compression/negotiator规则选择header的编码；空返回identity。
// 显式编码优先于通配，quality相同时保留原br/gzip偏好及请求顺序，禁止项不因通配重新启用。
func photoEditEncoding(header string) string {
	if header == "" {
		return "identity"
	}
	accepts := []photoEncodingSpec{}
	identity := false
	minimum := float64(1)
	for order, item := range strings.Split(header, ",") {
		parts := strings.Split(strings.TrimSpace(item), ";")
		name := strings.TrimSpace(parts[0])
		if name == "" || strings.ContainsAny(name, " \t\r\n") {
			continue
		}
		q := float64(1)
		for _, part := range parts[1:] {
			pair := strings.Split(strings.TrimSpace(part), "=")
			if pair[0] != "q" {
				continue
			}
			q = math.NaN()
			if len(pair) > 1 {
				prefix := photoQualityPrefix.FindString(strings.TrimSpace(pair[1]))
				if prefix != "" {
					q, _ = strconv.ParseFloat(prefix, 64)
				}
			}
			break
		}
		if strings.EqualFold(name, "identity") || name == "*" {
			identity = true
		}
		if q != 0 && !math.IsNaN(q) && q < minimum {
			minimum = q
		}
		accepts = append(accepts, photoEncodingSpec{name: name, quality: q, order: order})
	}
	if !identity {
		accepts = append(accepts, photoEncodingSpec{name: "identity", quality: minimum, order: len(strings.Split(header, ","))})
	}
	choices := []photoEncodingSpec{}
	for index, name := range []string{"br", "gzip", "deflate", "identity"} {
		best := photoEncodingSpec{name: name, order: -1, provided: index}
		for _, item := range accepts {
			specificity := 0
			if strings.EqualFold(name, item.name) {
				specificity = 1
			} else if item.name != "*" {
				continue
			}
			difference := float64(best.specificity - specificity)
			if difference == 0 {
				difference = best.quality - item.quality
			}
			if difference == 0 || math.IsNaN(difference) {
				difference = float64(best.order - item.order)
			}
			if difference < 0 {
				best = photoEncodingSpec{name: name, quality: item.quality, order: item.order, specificity: specificity, provided: index}
			}
		}
		if best.quality > 0 {
			choices = append(choices, best)
		}
	}
	// quality先排序；br和gzip是原支持运行时的固定偏好，其余按匹配精度/请求位置/支持位置排序。
	preferred := func(name string) int {
		switch name {
		case "br":
			return 0
		case "gzip":
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(choices, func(i, j int) bool {
		a, b := choices[i], choices[j]
		if a.quality != b.quality {
			return a.quality > b.quality
		}
		ap, bp := preferred(a.name), preferred(b.name)
		if ap != bp {
			return ap < bp
		}
		if a.specificity != b.specificity {
			return a.specificity > b.specificity
		}
		if a.order != b.order {
			return a.order < b.order
		}
		return a.provided < b.provided
	})
	if len(choices) == 0 {
		return "identity"
	}
	return choices[0].name
}

// photoEditCompression 在写头之前为r/size选择原1024字节阈值与编码，返回调用方必须关闭的压缩流。
// nil表示原样传输；HEAD和不接受压缩的客户端保留原Content-Length，不生成压缩正文。
func photoEditCompression(w http.ResponseWriter, r *http.Request, size int64) io.WriteCloser {
	if responseNoTransform(w.Header().Get("Cache-Control")) || size < 1024 || r.Method == "HEAD" {
		return nil
	}
	method := photoEditEncoding(r.Header.Get("Accept-Encoding"))
	var stream io.WriteCloser
	switch method {
	case "gzip":
		stream = gzip.NewWriter(w)
	case "deflate":
		stream = zlib.NewWriter(w)
	case "br":
		stream = brotli.NewWriterLevel(w, 4)
	default:
		return nil
	}
	w.Header().Set("Content-Encoding", method)
	w.Header().Del("Content-Length")
	return stream
}

// responseNoTransform 按原compression的完整指令匹配header；仅忽略JS空白和大小写，不接受带参数或名称子串。
// true表示不得压缩且不得由压缩器添加Vary；调用方已有的协商头仍须保留。
func responseNoTransform(header string) bool {
	for _, directive := range strings.Split(header, ",") {
		value := strings.TrimFunc(directive, func(c rune) bool { return unicode.IsSpace(c) && c != '\u0085' || c == '\ufeff' })
		if strings.EqualFold(value, "no-transform") {
			return true
		}
	}
	return false
}

// photoEditResponses 为普通/维护API统一保留原紧凑JSON、强ETag、HEAD/304及压缩协商；成功文件流不缓冲。
// 已在全局边界缓存的JSON由最外层完成，局部路由不能重复压缩同一正文。
func photoEditResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, normalized := w.(*fileJSONResponseWriter); normalized {
			next.ServeHTTP(w, r)
			return
		}
		response := &fileJSONResponseWriter{ResponseWriter: w}
		next.ServeHTTP(response, r)
		if !response.jsonResponse {
			return
		}
		body := response.body.Bytes()
		var compact bytes.Buffer
		if json.Compact(&compact, body) == nil {
			body = compact.Bytes()
		}
		panoramaTextHeaders(w, body)
		if response.status == 200 && panoramaFresh(r, w.Header().Get("ETag")) {
			w.Header().Del("Content-Type")
			w.Header().Del("Content-Length")
			w.Header().Del("Vary")
			w.WriteHeader(304)
			return
		}
		stream := photoEditCompression(w, r, int64(len(body)))
		w.WriteHeader(response.status)
		if stream != nil {
			// 先发布流式响应头，禁止net/http为小压缩结果自动补Content-Length。
			_ = http.NewResponseController(w).Flush()
		}
		if r.Method == "HEAD" {
			return
		}
		if stream != nil {
			_, _ = stream.Write(body)
			_ = stream.Close()
		} else {
			_, _ = w.Write(body)
		}
	})
}

// writePhotoEditJSON 用既有原JSON文本编码器向w写已建模value，保留HTML和Unicode分隔符字面值。
// status是已确认成功状态；编码失败在写头前返回错误，外层保留原方法错误边界。
func writePhotoEditJSON(w http.ResponseWriter, status int, value any) error {
	raw, e := domain.FutoJSON(value)
	if e != nil {
		return e
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, e = w.Write(raw)
	return e
}
