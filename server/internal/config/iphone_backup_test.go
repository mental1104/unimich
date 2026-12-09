package config

import (
	"encoding/json"
	"os"
	"testing"
)

// TestIphoneBackupReference 对照冻结 TS 配置函数的纯合成结果，确保请求侧启用、路径、时区及月份边界一致。
func TestIphoneBackupReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/iphone-backup.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases []struct {
		Env     map[string]string
		Library *string
		Error   bool
	}
	if e = json.Unmarshal(raw, &cases); e != nil {
		t.Fatal(e)
	}
	for i, row := range cases {
		_, monthSet := row.Env["IMMICH_FORK_IPHONE_BACKUP_MIN_MONTH"]
		config := IphoneBackup{LibraryID: row.Env["IMMICH_FORK_IPHONE_BACKUP_LIBRARY_ID"], Root: row.Env["IMMICH_FORK_IPHONE_BACKUP_ROOT"], Zone: row.Env["IMMICH_FORK_IPHONE_BACKUP_TIME_ZONE"], MinMonth: row.Env["IMMICH_FORK_IPHONE_BACKUP_MIN_MONTH"], MinMonthSet: monthSet, HistoricalRoot: row.Env["IMMICH_FORK_IPHONE_BACKUP_HISTORICAL_ROOT"]}
		value, e := config.Library()
		if (e != nil) != row.Error {
			t.Errorf("case %d: error=%v expectedError=%v", i, e, row.Error)
			continue
		}
		if (value == nil) != (row.Library == nil) || value != nil && *value != *row.Library {
			t.Errorf("case %d: unexpected library selection", i)
		}
	}
}
