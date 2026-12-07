package backup

import (
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"io"
	"os"
	"strings"
	"testing"
)

// TestOwnerTransformReference 对照原 TS 合成流结果，包含跨块 OWNER、旧名长短及 COPY 数据不改写；不执行数据库语句。
func TestOwnerTransformReference(t *testing.T) {
	raw, e := os.ReadFile("owner-transform-reference.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Cases []struct {
			Name, User, Expected string
			Chunks               []string
		} `json:"cases"`
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	for _, test := range fixture.Cases {
		t.Run(test.Name, func(t *testing.T) {
			inputs := make([]io.Reader, 0, len(test.Chunks))
			for _, chunk := range test.Chunks {
				inputs = append(inputs, strings.NewReader(chunk))
			}
			actual, e := io.ReadAll(newOwnerReader(io.MultiReader(inputs...), pgx.Identifier{test.User}.Sanitize()))
			if e != nil {
				t.Fatal(e)
			}
			if string(actual) != test.Expected {
				t.Fatalf("owner transform differs: got %q, want %q", actual, test.Expected)
			}
		})
	}
}

// TestLegacyClusterDumpBoundary 保留原 <=2.4.x 稳定版/构建元数据边界，供尚未迁移的集群恢复在写入前明确拒绝。
func TestLegacyClusterDumpBoundary(t *testing.T) {
	for _, test := range []struct {
		version string
		legacy  bool
	}{{"1.2.3", true}, {"2.4.0", true}, {"2.4.9+build.1970", true}, {"v2.4.1", true}, {"2.5.0", false}, {"3.4.2", false}, {"2.4.0-beta", false}, {"02.4.0", false}, {"2.4", false}} {
		t.Run(test.version, func(t *testing.T) {
			name := "immich-db-backup-19700101T000000-v" + test.version + "-pg17.sql.gz"
			if got := legacyClusterDump(name); got != test.legacy {
				t.Fatalf("legacy=%v, expected=%v", got, test.legacy)
			}
		})
	}
}
