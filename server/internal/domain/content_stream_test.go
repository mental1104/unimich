package domain

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"testing"
)

// TestContentStreamingParity 比较流式与内存规则在冻结图像、二进制和超限文件上的完整证据。
func TestContentStreamingParity(t *testing.T) {
	samples := [][]byte{[]byte("opaque file"), bytes.Repeat([]byte{42}, 64*1024*1024+1)}
	for _, pair := range contentPairs(t) {
		samples = append(samples, pair[0], pair[1])
	}
	for _, data := range samples {
		expected, err := InspectContent(data)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := InspectContentStream(context.Background(), bytes.NewReader(data))
		if err != nil || !reflect.DeepEqual(expected, actual) {
			t.Fatalf("Streaming identity differs: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := InspectContentStream(ctx, bytes.NewReader([]byte("content"))); !errors.Is(err, context.Canceled) {
		t.Fatal("Canceled inspection accepted")
	}
	if _, err := InspectContentStream(context.Background(), &contentFailReader{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("Failed stream accepted")
	}
}

// contentFailReader 模拟中途读取失败，不返回可信部分文件身份。
type contentFailReader struct{}

// Read 对调用方 buffer 返回固定 I/O 故障。
func (*contentFailReader) Read(buffer []byte) (int, error) { return 0, io.ErrClosedPipe }
