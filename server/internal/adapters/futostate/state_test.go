package futostate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestOriginalMigrationResources 确认本机冻结的原 up SQL/顺序未被本地实现静默替换。
// 源 JS 摘要只作为来源记录；真正 schema 执行和身份不变由独立容器专项验证。
func TestOriginalMigrationResources(t *testing.T) {
	data, e := os.ReadFile("migrations/sources.json")
	if e != nil {
		t.Fatal(e)
	}
	var manifest struct {
		Migrations []struct {
			Name, SourceFile, SourceSHA256, UpSQLSHA256 string
			Statements                                  int
		}
	}
	if e = json.Unmarshal(data, &manifest); e != nil {
		t.Fatal(e)
	}
	if len(manifest.Migrations) != len(migrationNames) {
		t.Fatal("migration count changed")
	}
	for i, source := range manifest.Migrations {
		if source.Name != migrationNames[i] {
			t.Fatal("migration order changed")
		}
		data, e := migrationFiles.ReadFile("migrations/" + source.Name + ".sql")
		if e != nil {
			t.Fatal(e)
		}
		lines := strings.SplitAfter(string(data), "\n")
		if len(lines) < 4 {
			t.Fatal("migration notice missing")
		}
		sql := strings.Join(lines[3:], "")
		hash := sha256.Sum256([]byte(sql))
		if hex.EncodeToString(hash[:]) != source.UpSQLSHA256 {
			t.Fatalf("migration %s SQL changed", source.Name)
		}
		if len(source.SourceSHA256) != 64 || source.SourceFile == "" || source.Statements < 1 {
			t.Fatal("migration provenance missing")
		}
	}
}

// TestMigrationLedgerPrefixes 接受空账本和连续原版本，拒绝未知版本、重排、缺口与多余记录。
func TestMigrationLedgerPrefixes(t *testing.T) {
	for n := 0; n <= len(migrationNames); n++ {
		if e := validateLedger(migrationNames[:n]); e != nil {
			t.Fatal(e)
		}
	}
	for _, ledger := range [][]string{{"future"}, {migrationNames[1]}, {migrationNames[0], migrationNames[2]}, {migrationNames[1], migrationNames[0]}, append(append([]string{}, migrationNames...), "future")} {
		if e := validateLedger(ledger); e == nil {
			t.Fatal("unsupported ledger accepted")
		}
	}
}
