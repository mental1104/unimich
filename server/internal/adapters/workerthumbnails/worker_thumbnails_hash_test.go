package workerthumbnails

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// TestWorkerThumbnailHashAgainstOriginal 在原Sharp实际生成的RGBA上逐字节比较Go与原thumbhash@0.1.1。
// 夹具必须来自隔离容器，测试不访问真实图片或使用手写期望代替原库结果。
func TestWorkerThumbnailHashAgainstOriginal(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_THUMBNAILS_NATIVE_TEST") != "isolated" {
		t.Skip("isolated native fixture required")
	}
	var reference struct {
		Cases []struct {
			Name, Thumbhash, RGBAPath string
			RGBAWidth, RGBAHeight     int
		}
	}
	raw, err := os.ReadFile("/tmp/worker-thumbnails-native-reference.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 47 {
		t.Fatal("Incomplete native hash fixture")
	}
	for i, c := range reference.Cases {
		rgba, err := os.ReadFile(c.RGBAPath)
		if err != nil {
			t.Fatal(err)
		}
		hash, err := rgbaThumbHash(c.RGBAWidth, c.RGBAHeight, rgba)
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(hash) != c.Thumbhash {
			t.Fatalf("ThumbHash case %d %s mismatch: %x want %s", i, c.Name, hash, c.Thumbhash)
		}
	}
	t.Logf("Matched %d original ThumbHash values", len(reference.Cases))
}
