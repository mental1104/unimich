package contentremote

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"io"
	"os"
	"testing"
	"time"
)

// TestComputePlatformCommands 核对固定Mac/Windows启动命令并拒绝shell注入和未知平台。
// t接收纯配置断言，不读取凭据或连接网络。
func TestComputePlatformCommands(t *testing.T) {
	for _, test := range []struct {
		platform, path, want string
		invalid              bool
	}{
		{"", "/opt/content-compute", "exec /usr/bin/caffeinate -i /opt/content-compute --stdio", false},
		{"darwin", "/opt/content-compute", "exec /usr/bin/caffeinate -i /opt/content-compute --stdio", false},
		{"windows", "C:/Unimich/content-compute.exe", "cmd.exe /d /c C:/Unimich/content-compute.exe --stdio", false},
		{"windows", "C:/Unimich/tool.exe&exit", "", true},
		{"windows", "C:/Program Files/tool.exe", "", true},
		{"windows", "/opt/tool.exe", "", true},
		{"darwin", "/opt/tool;exit", "", true},
		{"unknown", "/opt/tool", "", true},
	} {
		got, err := (Config{Platform: test.platform, Executable: test.path}).command()
		if (err != nil) != test.invalid || (!test.invalid && got != test.want) {
			t.Fatal("Unsafe or incorrect platform command")
		}
	}
}

// zeroContentReader 生成有界合成负载使用的零字节，不读取或缓存真实原片。
type zeroContentReader struct{}

// Read 将借用buffer清零并返回全长；调用方必须用LimitReader限制总量。
func (zeroContentReader) Read(buffer []byte) (int, error) { clear(buffer); return len(buffer), nil }

// TestOwnedComputeThroughput 在显式允许下传输256MiB合成流，核对完整摘要并报告端到端吞吐。
// t仅在授权SSH配置下运行；不访问数据库、生产队列或真实文件，不等同于冷盘全库基准。
func TestOwnedComputeThroughput(t *testing.T) {
	if os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_BENCHMARK") != "true" {
		t.Skip("Owned throughput test required")
	}
	cfg := Config{Address: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_ADDRESS"), User: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_USER"), KeyFile: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_KEY"), KnownHosts: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_HOSTS"), Executable: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_EXECUTABLE"), Platform: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_PLATFORM")}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	const size int64 = 256 * 1024 * 1024
	one, two := sha1.New(), sha256.New()
	if _, err := io.Copy(io.MultiWriter(one, two), io.LimitReader(zeroContentReader{}, size)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c := NewComputer(ctx, cfg)
	defer c.Close()
	started := time.Now()
	evidence, failure, err := c.InspectContent(ctx, io.LimitReader(zeroContentReader{}, size), size, nil)
	elapsed := time.Since(started)
	if err != nil || failure != "" || evidence.Size != size || !bytes.Equal(evidence.FileSHA1, one.Sum(nil)) || !bytes.Equal(evidence.FileSHA256, two.Sum(nil)) {
		t.Fatalf("Throughput payload verification failed: %v", err)
	}
	t.Logf("Verified 256 MiB stream in %.3fs: %.1f MiB/s", elapsed.Seconds(), 256/elapsed.Seconds())
}
