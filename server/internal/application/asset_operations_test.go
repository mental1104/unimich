package application

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// TestBulkChecksumReference 对照冻结 TS fromChecksum 的独立原生输出，覆盖前缀截断、宽松 base64 和 UTF16 分支。
func TestBulkChecksumReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/bulk-checksum.json")
	if e != nil {
		t.Fatal(e)
	}
	var rows []struct{ Input, Hex string }
	if e = json.Unmarshal(raw, &rows); e != nil {
		t.Fatal(e)
	}
	for _, row := range rows {
		if actual := hex.EncodeToString(bulkChecksum(row.Input)); actual != row.Hex {
			t.Errorf("checksum reference mismatch: input=%q actual=%q expected=%q", row.Input, actual, row.Hex)
		}
	}
}
