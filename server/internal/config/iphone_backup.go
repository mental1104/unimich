package config

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed iana-zone-names.json
var ianaZoneNamesJSON []byte

// validBackupZone 保留 Luxon 对 UTC 固定偏移、系统默认及 IANA 名称大小写的校验，不改变实际媒体时间。
func validBackupZone(zone string) bool {
	lower := strings.ToLower(zone)
	if lower == "local" || lower == "system" || lower == "default" || regexp.MustCompile(`(?i)^utc(?:[+-]\d{1,2}(?::\d{2})?)?$`).MatchString(zone) {
		return true
	}
	if _, e := time.LoadLocation(zone); e == nil {
		return true
	}
	var names []string
	if json.Unmarshal(ianaZoneNamesJSON, &names) != nil {
		return false
	}
	for _, name := range names {
		if strings.EqualFold(name, zone) {
			_, e := time.LoadLocation(name)
			return e == nil
		}
	}
	return false
}

// BackupTimeLocation 返回已验证zone对应的真实IANA/固定偏移时区，保留Luxon接受的大小写及system/local别名。
func BackupTimeLocation(zone string) (*time.Location, error) {
	lower := strings.ToLower(zone)
	if lower == "local" || lower == "system" || lower == "default" {
		return time.Local, nil
	}
	if strings.HasPrefix(lower, "utc") {
		suffix := zone[3:]
		if suffix == "" {
			return time.UTC, nil
		}
		sign := 1
		if suffix[0] == '-' {
			sign = -1
		}
		parts := strings.Split(suffix[1:], ":")
		hour, err := strconv.Atoi(parts[0])
		if err != nil {
			return nil, err
		}
		minute := 0
		if len(parts) > 1 {
			minute, err = strconv.Atoi(parts[1])
			if err != nil {
				return nil, err
			}
		}
		return time.FixedZone(zone, sign*(hour*3600+minute*60)), nil
	}
	location, err := time.LoadLocation(zone)
	if err == nil {
		return location, nil
	}
	var names []string
	if json.Unmarshal(ianaZoneNamesJSON, &names) == nil {
		for _, name := range names {
			if strings.EqualFold(name, zone) {
				return time.LoadLocation(name)
			}
		}
	}
	return nil, err
}

// IphoneBackup 保存原备份环境值；校验按需要在请求执行时进行，不将错误备份配置扩展为全 API 启动失败。
type IphoneBackup struct {
	LibraryID, Root, Zone, MinMonth, HistoricalRoot string
	MinMonthSet                                     bool
	UploadsPaused, VideosPaused                     bool
	SnapshotRoot                                    string
}

// loadIphoneBackup 捕获原环境变量，不访问媒体目录、不验证或迁移真实图库。
func loadIphoneBackup() IphoneBackup {
	month, set := os.LookupEnv("IMMICH_FORK_IPHONE_BACKUP_MIN_MONTH")
	return IphoneBackup{LibraryID: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_LIBRARY_ID"), Root: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_ROOT"), Zone: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_TIME_ZONE"), MinMonth: month, MinMonthSet: set, HistoricalRoot: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_HISTORICAL_ROOT"), UploadsPaused: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_UPLOADS_ENABLED") == "false", VideosPaused: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_VIDEOS_ENABLED") == "false", SnapshotRoot: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_SNAPSHOT_ROOT")}
}

// Library 返回启用且配置有效的库 ID，未启用返回 nil；不创建或探测 root，错误文案不泄漏路径。
func (b IphoneBackup) Library() (*string, error) {
	if b.LibraryID == "" {
		return nil, nil
	}
	invalid := errors.New("Invalid iPhone backup configuration")
	if !regexp.MustCompile(`(?i)^(?:[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`).MatchString(b.LibraryID) || !filepath.IsAbs(b.Root) {
		return nil, invalid
	}
	zone := b.Zone
	if zone == "" {
		zone = "Asia/Shanghai"
	}
	if !validBackupZone(zone) {
		return nil, invalid
	}
	if b.MinMonthSet && !regexp.MustCompile(`^\d{4}(0[1-9]|1[0-2])$`).MatchString(b.MinMonth) {
		return nil, invalid
	}
	if b.HistoricalRoot != "" {
		if !filepath.IsAbs(b.HistoricalRoot) {
			return nil, invalid
		}
		for _, pair := range [][2]string{{b.Root, b.HistoricalRoot}, {b.HistoricalRoot, b.Root}} {
			relative, e := filepath.Rel(pair[0], pair[1])
			if e == nil && (relative == "." || relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))) {
				return nil, invalid
			}
		}
	}
	value := b.LibraryID
	return &value, nil
}
