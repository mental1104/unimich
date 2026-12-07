package application

import (
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestTextEmbeddingKeyReference 使用冻结原 Node 摘要验证 Unicode、空语言、世代与连接歧义，不靠复制 Go 实现产生期望。
func TestTextEmbeddingKeyReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/text-embedding-key-vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var reference struct {
		Vectors []struct {
			Revision, ModelName, Query, Key string
			Language                        *string
		}
	}
	if e = json.Unmarshal(raw, &reference); e != nil {
		t.Fatal(e)
	}
	if len(reference.Vectors) != 10 {
		t.Fatal("incomplete reference corpus")
	}
	for _, row := range reference.Vectors {
		got := textEmbeddingKey(row.Revision, domain.TextEncodingRequest{ModelName: row.ModelName, Query: row.Query, Language: row.Language})
		if got != row.Key {
			t.Fatalf("scope hash mismatch: got %s want %s", got, row.Key)
		}
	}
}

// TestTextEmbeddingLRUAndPrivacy 验证固定容量 100、命中刷新顺序、模型/语言隔离与快照不含查询明文。
func TestTextEmbeddingLRUAndPrivacy(t *testing.T) {
	c := NewTextEmbeddingCache("1970")
	requests := make([]domain.TextEncodingRequest, 101)
	for n := range requests {
		requests[n] = domain.TextEncodingRequest{ModelName: "fixture1970", Query: "private-synthetic-snow-" + strconv.Itoa(n)}
	}
	for n := 0; n < 100; n++ {
		c.Set(requests[n], "[1,0]")
	}
	if _, ok := c.Get(requests[0]); !ok {
		t.Fatal("cache hit lost")
	}
	c.Set(requests[100], "[0,1]")
	if _, ok := c.Get(requests[1]); ok {
		t.Fatal("least recent entry retained")
	}
	if _, ok := c.Get(requests[0]); !ok {
		t.Fatal("recently used entry evicted")
	}
	if len(c.Snapshot()) != 100 {
		t.Fatal("capacity not enforced")
	}
	changed := requests[0]
	changed.ModelName = "other"
	if _, ok := c.Get(changed); ok {
		t.Fatal("model scope crossed")
	}
	language := ""
	changed = requests[0]
	changed.Language = &language
	if _, ok := c.Get(changed); ok {
		t.Fatal("empty language merged with absent")
	}
	raw, e := json.Marshal(c.Snapshot())
	if e != nil || strings.Contains(string(raw), "private-synthetic-snow") {
		t.Fatal("query text persisted in snapshot")
	}
}

// TestTextEmbeddingRestoreOwnership 核对恢复只接受同世代、不覆盖新值，且输入/输出语言指针与时间均独立。
func TestTextEmbeddingRestoreOwnership(t *testing.T) {
	language := "zh"
	request := domain.TextEncodingRequest{ModelName: "fixture1970", Query: "雪", Language: &language}
	c := NewTextEmbeddingCache("r1")
	c.Set(request, "[1,0]")
	language = "en"
	rows := c.Snapshot()
	if rows[0].Language == nil || *rows[0].Language != "zh" {
		t.Fatal("input language pointer borrowed")
	}
	stamp := time.Date(1970, 1, 2, 0, 0, 0, 123456000, time.UTC)
	rows[0].LastUsedAt = stamp
	rows[0].Embedding = "[0,1]"
	restarted := NewTextEmbeddingCache("r1")
	restarted.Restore(rows)
	rows[0].LastUsedAt = time.Time{}
	*rows[0].Language = "changed"
	snapshot := restarted.Snapshot()
	if *snapshot[0].Language != "zh" || !snapshot[0].LastUsedAt.Equal(stamp.Truncate(time.Millisecond)) {
		t.Fatal("restored snapshot borrowed input or changed precision")
	}
	zh := "zh"
	request.Language = &zh
	restarted.Set(request, "[2,0]")
	restarted.Restore(c.Snapshot())
	got, ok := restarted.Get(request)
	if !ok || got != "[2,0]" {
		t.Fatal("restoration overwrote new value")
	}
	other := NewTextEmbeddingCache("r2")
	other.Restore(c.Snapshot())
	if len(other.Snapshot()) != 0 {
		t.Fatal("old revision restored")
	}
	*snapshot[0].Language = "mutated"
	if reflect.DeepEqual(snapshot, restarted.Snapshot()) {
		t.Fatal("snapshot mutability not independent")
	}
}
