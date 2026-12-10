package contentremote

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"golang.org/x/crypto/ssh/knownhosts"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

import "github.com/mental1104/immich/server/internal/domain"

// fixtureVersions 返回现有三种图像的原始及元数据版本；t接收读取断言，不生成私人样本。
func fixtureVersions(t *testing.T) [][2][]byte {
	t.Helper()
	raw, err := os.ReadFile("../../domain/testdata/backup-image.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct{ Source, Restored, Error string }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	pairs := [][2][]byte{{[]byte("opaque RAW or video bytes"), []byte("opaque RAW or video bytes")}}
	for _, entry := range fixture.Cases {
		if entry.Error != "" || entry.Restored == "" {
			continue
		}
		a, e := base64.StdEncoding.DecodeString(entry.Source)
		if e != nil {
			t.Fatal(e)
		}
		b, e := base64.StdEncoding.DecodeString(entry.Restored)
		if e != nil {
			t.Fatal(e)
		}
		pairs = append(pairs, [2][]byte{a, b})
	}
	if len(pairs) < 4 {
		t.Fatal("Missing content formats")
	}
	return pairs
}

// TestComputeFrames 验证多帧解析、旧恢复版本、失败后的下一帧及截断拒绝，不访问网络。
func TestComputeFrames(t *testing.T) {
	var input, output bytes.Buffer
	var expected []Result
	for _, pair := range fixtureVersions(t) {
		for _, data := range pair {
			e, err := domain.InspectContent(data)
			if err != nil {
				t.Fatal(err)
			}
			if err = writeRequest(&input, bytes.NewReader(data), int64(len(data)), nil); err != nil {
				t.Fatal(err)
			}
			e.Recovery = nil
			expected = append(expected, Result{Evidence: e})
		}
		logical, err := domain.InspectContent(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if len(logical.Recovery) > 0 {
			if err = writeRequest(&input, bytes.NewReader(pair[0]), int64(len(pair[0])), logical.Recovery); err != nil {
				t.Fatal(err)
			}
			logical.Recovery = nil
			expected = append(expected, Result{Evidence: logical})
		}
	}
	// 空间不足的JPEG是解析失败，不得把下一个完整帧一起吞掉。
	bad := []byte{0xff, 0xd8, 0xff, 0xe1, 0, 20, 0}
	if err := writeRequest(&input, bytes.NewReader(bad), int64(len(bad)), nil); err != nil {
		t.Fatal(err)
	}
	expected = append(expected, Result{Failure: "fingerprint-failed"})
	data := []byte("after failed image")
	e, _ := domain.InspectContent(data)
	expected = append(expected, Result{Evidence: e})
	if err := writeRequest(&input, bytes.NewReader(data), int64(len(data)), nil); err != nil {
		t.Fatal(err)
	}
	if err := Serve(context.Background(), &input, &output); err != nil {
		t.Fatal(err)
	}
	for _, want := range expected {
		got, err := readResult(&output)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("Remote parity differs: %v", err)
		}
	}
	if output.Len() != 0 {
		t.Fatal("Unexpected result frames")
	}
	input.Reset()
	output.Reset()
	_ = writeRequest(&input, bytes.NewReader([]byte("short")), 20, nil)
	if Serve(context.Background(), &input, &output) == nil || output.Len() != 0 {
		t.Fatal("Truncated frame accepted")
	}
}

// TestOwnedComputeSSH 在显式受信测试配置下走真实Mac/Windows连接，核对原片及旧恢复版本和取消；默认跳过。
func TestOwnedComputeSSH(t *testing.T) {
	address := os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_ADDRESS")
	if address == "" {
		t.Skip("Owned remote SSH configuration required")
	}
	cfg := Config{Address: address, User: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_USER"), KeyFile: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_KEY"), KnownHosts: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_HOSTS"), Executable: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_EXECUTABLE"), Platform: os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_PLATFORM")}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	limit := 45 * time.Second
	if os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_REPAIR_INPUT") != "" {
		limit = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c := NewComputer(ctx, cfg)
	defer c.Close()
	count := 0
	for _, pair := range fixtureVersions(t) {
		for _, data := range pair {
			want, err := domain.InspectContent(data)
			if err != nil {
				t.Fatal(err)
			}
			got, failure, err := c.InspectContent(ctx, bytes.NewReader(data), int64(len(data)), nil)
			want.Recovery = nil
			if err != nil || failure != "" || !reflect.DeepEqual(got, want) {
				t.Fatalf("Remote fingerprint differs: %v %s", err, failure)
			}
			count++
		}
		want, err := domain.InspectContent(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if len(want.Recovery) > 0 {
			got, failure, err := c.InspectContent(ctx, bytes.NewReader(pair[0]), int64(len(pair[0])), want.Recovery)
			want.Recovery = nil
			if err != nil || failure != "" || !reflect.DeepEqual(got, want) {
				t.Fatalf("Remote recovery differs: %v %s", err, failure)
			}
			count++
		}
	}
	count += verifyRepairSamplesSSH(t, ctx, c)
	// 连接中断不能返回成功或回落本地计算；重试由NAS队列负责。
	_ = c.conn.Close()
	if _, _, err := c.InspectContent(ctx, bytes.NewReader([]byte("disconnect")), 10, nil); err == nil {
		t.Fatal("Disconnected remote accepted")
	}
	// 把本机客户端公钥冒充主机密钥，必须被严格拒绝，不自动登记新主机。
	key, _, err := cfg.authentication()
	if err != nil {
		t.Fatal(err)
	}
	wrong := filepath.Join(t.TempDir(), "known_hosts")
	if err = os.WriteFile(wrong, []byte(knownhosts.Line([]string{cfg.Address}, key.PublicKey())+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	badConfig := cfg
	badConfig.KnownHosts = wrong
	rejected := NewComputer(ctx, badConfig)
	defer rejected.Close()
	if _, _, err = rejected.InspectContent(ctx, bytes.NewReader([]byte("untrusted")), 9, nil); err == nil {
		t.Fatal("Untrusted host accepted")
	}
	// 已建立的会话必须随任务取消关闭，后续原片不再读取或返回成功。
	cancel()
	if _, _, err := c.InspectContent(ctx, bytes.NewReader([]byte("canceled")), 8, nil); err == nil {
		t.Fatal("Canceled remote accepted")
	}
	t.Logf("Remote verified %d original/recovery computations, disconnect, host rejection and cancellation", count)
}

// verifyRepairSamplesSSH 在显式私有清单下对照本地与真实远端的修复后证据；未设置时不读取任何照片。
// ctx 约束全部传输，c 由调用方独占；t 仅输出样本序号及通用错误，返回已通过数量。
func verifyRepairSamplesSSH(t *testing.T, ctx context.Context, c *Computer) int {
	t.Helper()
	input := os.Getenv("UNIMICH_CONTENT_COMPUTE_TEST_REPAIR_INPUT")
	if input == "" {
		return 0
	}
	if !strings.HasPrefix(input, "/tmp/content-failure-evidence-") || filepath.Base(input) != "sources.json" {
		t.Fatal("Private remote repair fixture required")
	}
	raw, err := os.ReadFile(input)
	if err != nil {
		t.Fatal("Remote repair fixture unavailable")
	}
	var paths []string
	if json.Unmarshal(raw, &paths) != nil || len(paths) == 0 || len(paths) > 50 {
		t.Fatal("Invalid remote repair fixture")
	}
	for i, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			t.Fatalf("Remote repair sample %d unavailable", i)
		}
		data, err := io.ReadAll(io.LimitReader(file, 64*1024*1024+1))
		_ = file.Close()
		if err != nil || len(data) > 64*1024*1024 {
			t.Fatal("Remote repair sample size invalid")
		}
		want, err := domain.InspectContent(data)
		if err != nil {
			t.Fatalf("Repair sample %d local inspection failed", i)
		}
		want.Recovery = nil
		got, failure, err := c.InspectContent(ctx, bytes.NewReader(data), int64(len(data)), nil)
		if err != nil || failure != "" || !reflect.DeepEqual(got, want) {
			t.Fatalf("Repair sample %d remote evidence differs", i)
		}
	}
	return len(paths)
}

// TestComputeFailedInput 验证原片流读失败不会生成成功回执，及回执长度上限保护。
func TestComputeFailedInput(t *testing.T) {
	var input bytes.Buffer
	if writeRequest(&input, io.LimitReader(bytes.NewReader([]byte("x")), 1), 10, nil) == nil {
		t.Fatal("Short source accepted")
	}
	if _, err := readResult(bytes.NewReader([]byte{255, 255, 255, 255})); err == nil {
		t.Fatal("Unbounded result accepted")
	}
}
