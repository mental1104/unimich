package useragent

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"os"
	"reflect"
	"testing"
)

// TestFrozenOriginalAgent 使用原Node库实际输出的完整浏览器版本、系统和未知样本检查固定Go适配器。
func TestFrozenOriginalAgent(t *testing.T) {
	raw, e := os.ReadFile("testdata/original-reference.json")
	if e != nil {
		t.Fatal(e)
	}
	var ref struct {
		SourceImage string
		Version     string
		Cases       []struct {
			UA       string
			Expected domain.BrowserAgent
		}
	}
	if e = json.Unmarshal(raw, &ref); e != nil {
		t.Fatal(e)
	}
	if ref.Version != "2.0.10" || len(ref.Cases) != 14 {
		t.Fatal("original reference identity differs")
	}
	p, e := New()
	if e != nil {
		t.Fatal(e)
	}
	for n, item := range ref.Cases {
		value, e := p.Parse(context.Background(), item.UA)
		if e != nil || !reflect.DeepEqual(value, item.Expected) {
			t.Fatalf("sample %d got %+v want %+v error %v", n, value, item.Expected, e)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = p.Parse(ctx, "private input not logged"); !errors.Is(e, context.Canceled) {
		t.Fatal("cancelled parse was not cancelled")
	}
	if _, e = p.Parse(context.Background(), "unimich1970"); e != nil {
		t.Fatal("cancelled parse poisoned next request")
	}
}
