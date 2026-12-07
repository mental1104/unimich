// Package httpfetch 复用原fetch的响应协商与解码，不持有凭据或业务配置。
package httpfetch

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

// AcceptEncoding 对独立请求及跳转沿用原fetch按当前协议生成的公开协商头，不附加安装身份。
func AcceptEncoding(request *http.Request) {
	encoding := "gzip, deflate"
	if request.URL.Scheme == "https" {
		encoding = "br, gzip, deflate"
	}
	request.Header.Set("Accept-Encoding", encoding)
}

// ResponseBytes 按原undici倒序解码至多五个Content-Encoding；未知编码让整个响应保持原字节。
// 只回收本函数创建的解码器，原HTTP响应Body仍由fetch负责关闭；不新增上游没有的实体限额。
func ResponseBytes(response *http.Response) ([]byte, error) {
	header := strings.ToLower(response.Header.Get("Content-Encoding"))
	codings := []string{}
	if header != "" {
		codings = strings.Split(header, ",")
	}
	if len(codings) > 5 {
		return nil, errors.New("too many content encodings")
	}
	for _, coding := range codings {
		switch strings.TrimSpace(coding) {
		case "gzip", "x-gzip", "deflate", "br", "zstd":
		default:
			return io.ReadAll(response.Body)
		}
	}
	var reader io.Reader = response.Body
	closers := []func(){}
	defer func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}()
	for i := len(codings) - 1; i >= 0; i-- {
		switch strings.TrimSpace(codings[i]) {
		case "gzip", "x-gzip":
			stream, err := gzip.NewReader(reader)
			if err != nil {
				return nil, err
			}
			closers = append(closers, func() { _ = stream.Close() })
			reader = stream
		case "deflate":
			buffer := bufio.NewReader(reader)
			first, err := buffer.Peek(1)
			if err != nil {
				return nil, err
			}
			var stream io.ReadCloser
			// 原InflateStream按首字节低四位识别zlib，否则按裸deflate解码。
			if first[0]&15 == 8 {
				stream, err = zlib.NewReader(buffer)
			} else {
				stream = flate.NewReader(buffer)
			}
			if err != nil {
				return nil, err
			}
			closers = append(closers, func() { _ = stream.Close() })
			reader = stream
		case "br":
			reader = brotli.NewReader(reader)
		case "zstd":
			stream, err := zstd.NewReader(reader, zstd.WithDecoderConcurrency(1))
			if err != nil {
				return nil, err
			}
			closers = append(closers, stream.Close)
			reader = stream
		}
	}
	data, err := io.ReadAll(reader)
	// 原gzip/deflate/Brotli使用宽松finishFlush；缺尾部但已产出的完整JSON保留，校验和或非法流错误仍拒绝。
	if errors.Is(err, io.ErrUnexpectedEOF) && !strings.Contains(header, "zstd") {
		return data, nil
	}
	return data, err
}
