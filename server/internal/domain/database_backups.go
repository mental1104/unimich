package domain

import "regexp"

var backupNamePattern = regexp.MustCompile(`^[\da-zA-Z_\-.]+\.sql(?:\.gz)?$`)

var routineBackupPattern = regexp.MustCompile(`^immich-db-backup-(?:[0-9]+|[0-9]{8}T[0-9]{6}-v.*-pg.*)\.sql\.gz$`)
var failedBackupPattern = regexp.MustCompile(`^immich-db-backup-.*\.sql\.gz\.tmp$`)

// RoutineBackupName 保留原新旧日常备份命名规则，排除 uploaded- 和 restore-point- 前缀。
func RoutineBackupName(name string) bool { return routineBackupPattern.MatchString(name) }

// FailedBackupName 只匹配原日常导出未发布的 .tmp 名称，不把任意临时文件列入保留策略。
func FailedBackupName(name string) bool { return failedBackupPattern.MatchString(name) }

// ValidBackupName 检查 name 是否符合原 ASCII sql/sql.gz 文件名规则，不允许路径分隔符。
func ValidBackupName(name string) bool { return backupNamePattern.MatchString(name) }

// DatabaseBackup 是原公开备份目录项；不含数据库连接信息或文件正文。
type DatabaseBackup struct {
	Filename string `json:"filename"`
	Filesize int64  `json:"filesize"`
	Timezone string `json:"timezone"`
}
