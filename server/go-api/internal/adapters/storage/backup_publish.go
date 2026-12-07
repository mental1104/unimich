package storage

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/adapters/globmatch"
	"github.com/mental1104/immich/server/go-api/internal/config"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

var backupGlobOnce sync.Once
var backupGlob *globmatch.Matcher
var backupGlobErr error
var backupDateTags = []string{"SubSecDateTimeOriginal", "SubSecCreateDate", "DateTimeOriginal", "CreationDate", "CreateDate", "MediaCreateDate", "DateTimeCreated", "GPSDateTime", "DateTimeUTC", "SonyDateTime2", "SourceImageCreateTime"}

// backupWithin 判断规范化candidate是否等于root或位于其内，不用字符串前缀误认同名目录。
func backupWithin(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	return err == nil && (relative == "." || filepath.IsLocal(relative))
}

// ResolveBackupTarget 在ctx下解析target各根与所有import路径，保留原根归属及历史根重叠拒绝顺序。
func (s *MediaFiles) ResolveBackupTarget(ctx context.Context, target domain.BackupUploadTarget) (domain.BackupUploadTarget, error) {
	if err := ctx.Err(); err != nil {
		return target, err
	}
	var err error
	target.Root, err = filepath.EvalSymlinks(target.Root)
	if err != nil {
		return target, err
	}
	if target.HistoricalRoot != "" {
		target.HistoricalRoot, err = filepath.EvalSymlinks(target.HistoricalRoot)
		if err != nil {
			return target, err
		}
	}
	imports := make([]string, 0, len(target.ImportPaths))
	for _, path := range target.ImportPaths {
		actual, err := filepath.EvalSymlinks(path)
		if err != nil {
			return target, err
		}
		actual, err = filepath.Abs(actual)
		if err != nil {
			return target, err
		}
		imports = append(imports, actual)
	}
	target.ImportPaths = imports
	roots := []string{target.Root}
	if target.HistoricalRoot != "" {
		roots = append(roots, target.HistoricalRoot)
	}
	for _, root := range roots {
		allowed := false
		for _, path := range imports {
			allowed = allowed || backupWithin(path, root)
		}
		if !allowed {
			return target, &domain.Fault{Kind: domain.Invalid, Message: "iPhone backup root is outside the library import paths"}
		}
	}
	if target.HistoricalRoot != "" && (backupWithin(target.Root, target.HistoricalRoot) || backupWithin(target.HistoricalRoot, target.Root)) {
		return target, &domain.Fault{Kind: domain.Invalid, Message: "iPhone historical backup root overlaps the backup root"}
	}
	return target, nil
}

// backupFallbackClock 将DTO瞬间转换为配置的当地时间；该时区仅用于没有可用EXIF时的回退。
func backupFallbackClock(instant time.Time, zone string) (time.Time, error) {
	location, err := config.BackupTimeLocation(zone)
	if err != nil {
		return time.Time{}, err
	}
	return instant.In(location), nil
}

// backupCaptureClock 在ctx下只读运行镜像固定ExifTool，按冻结firstDateTime顺序选择日历；工具失败沿用原DTO回退。
func (s *MediaFiles) backupCaptureClock(ctx context.Context, input domain.MediaCreate, target domain.BackupUploadTarget) (time.Time, error) {
	relative, err := s.relative(input.File)
	if err != nil {
		return time.Time{}, err
	}
	file, err := s.root.Open(relative)
	if err != nil {
		return time.Time{}, err
	}
	defer file.Close()
	args := []string{"/usr/local/lib/unimich-exiftool/exiftool", "-use", "MWG", "-json", "-api", "largefilesupport=1", "-api", "struct=0", "-api", "geolocation"}
	if input.File.Type == "VIDEO" {
		args = append(args, "-ee")
	}
	for _, tag := range backupDateTags {
		args = append(args, "-"+tag)
	}
	args = append(args, "/proc/self/fd/3")
	// 冻结工具任务最多两分钟；超时与原读取失败一样使用上传日期回退。
	toolContext, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(toolContext, "/usr/bin/perl", args...)
	command.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "TZ=UTC"}
	command.ExtraFiles = []*os.File{file}
	output, err := command.Output()
	if ctx.Err() != nil {
		return time.Time{}, ctx.Err()
	}
	if err == nil && len(output) <= 16*1024*1024 {
		var rows []map[string]json.RawMessage
		if json.Unmarshal(output, &rows) == nil && len(rows) > 0 {
			for _, tag := range backupDateTags {
				var value string
				if json.Unmarshal(rows[0][tag], &value) == nil {
					if date, ok := backupParsedClock(value); ok {
						return date, nil
					}
				}
			}
		}
	}
	return backupFallbackClock(input.CreatedAt, target.TimeZone)
}

// backupExcluded 调用无宿主能力的固定第三方规则，精确保留原nocase、dot、brace与extglob匹配语义。
func backupExcluded(ctx context.Context, path string, patterns []string) (bool, error) {
	if len(patterns) == 0 {
		return false, nil
	}
	backupGlobOnce.Do(func() { backupGlob, backupGlobErr = globmatch.New() })
	if backupGlobErr != nil {
		return false, backupGlobErr
	}
	for _, pattern := range patterns {
		matched, err := backupGlob.Match(ctx, path, pattern)
		if err != nil || matched {
			return matched, err
		}
	}
	return false, nil
}

// backupCopyContext 在每块读取前检查ctx，避免取消后继续大文件拷贝；数据从已有打开文件只读获取。
type backupCopyContext struct {
	ctx    context.Context
	reader io.Reader
}

// Read 将p交给底层读取，已取消时返回取消错误，不再产生新的文件字节。
func (r backupCopyContext) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// copyExclusiveBackup 在已打开root下将source完整写入唯一临时文件再无覆盖链接到target；失败只删除自有临时文件。
func copyExclusiveBackup(ctx context.Context, root *os.Root, source io.Reader, target string, mode os.FileMode) error {
	temporary := target + "." + domain.NewFutoUUID() + ".tmp"
	file, err := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer root.Remove(temporary)
	_, copyErr := io.Copy(file, backupCopyContext{ctx, source})
	if mode == 0600 && copyErr == nil {
		copyErr = errors.Join(file.Chmod(0600), file.Sync())
	}
	closeErr := file.Close()
	if err = errors.Join(copyErr, closeErr); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return root.Link(temporary, target)
}

// PublishBackup 在原851锁内发布input，reserved查询路径唯一键；只对EEXIST尝试下一后缀，已成功路径随错误一并返回供撤销。
func (s *MediaFiles) PublishBackup(ctx context.Context, target domain.BackupUploadTarget, input domain.MediaCreate, reserved func([]byte) (bool, error)) (publication domain.BackupPublication, err error) {
	clock, err := s.backupCaptureClock(ctx, input, target)
	if err != nil {
		return publication, err
	}
	root := target.Root
	if target.MinMonth != "" && clock.Format("200601") < target.MinMonth {
		if target.HistoricalRoot == "" {
			return publication, &domain.Fault{Kind: domain.Invalid, Message: "Photo predates the configured backup start month"}
		}
		root = target.HistoricalRoot
	}
	extension := filepath.Ext(input.File.Name)
	if !regexp.MustCompile(`(?i)^\.[a-z\d]+$`).MatchString(extension) {
		return publication, errors.New("Invalid iPhone backup timestamp or extension")
	}
	handle, err := os.OpenRoot(root)
	if err != nil {
		return publication, err
	}
	defer handle.Close()
	parent := ""
	for _, folder := range []string{clock.Format("2006"), clock.Format("01")} {
		parent = filepath.Join(parent, folder)
		if err = handle.Mkdir(parent, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return publication, err
		}
		actual, err := filepath.EvalSymlinks(filepath.Join(root, parent))
		if err != nil {
			return publication, err
		}
		if !backupWithin(root, actual) {
			return publication, &domain.Fault{Kind: domain.Invalid, Message: "iPhone backup destination escapes the configured root"}
		}
	}
	relative, err := s.relative(input.File)
	if err != nil {
		return publication, err
	}
	source, err := s.root.Open(relative)
	if err != nil {
		return publication, err
	}
	defer source.Close()
	base := filepath.Join(parent, "IMG_"+clock.Format("20060102_150405"))
	for index := 0; index < 1000; index++ {
		if err = ctx.Err(); err != nil {
			return publication, err
		}
		name := base
		if index > 0 {
			name += fmt.Sprintf("+%d", index)
		}
		name += extension
		destination := filepath.Join(root, name)
		excluded, err := backupExcluded(ctx, destination, target.ExclusionPatterns)
		if err != nil {
			return publication, err
		}
		if excluded {
			return publication, &domain.Fault{Kind: domain.Invalid, Message: "iPhone backup destination is excluded from the library"}
		}
		hash := sha1.Sum([]byte("path:" + destination))
		occupied, err := reserved(hash[:])
		if err != nil {
			return publication, err
		}
		if occupied {
			continue
		}
		if _, err = source.Seek(0, io.SeekStart); err != nil {
			return publication, err
		}
		if err = copyExclusiveBackup(ctx, handle, source, name, 0644); errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return publication, err
		}
		publication.OriginalPath = destination
		if input.Sidecar != nil {
			sideRelative, err := s.relative(*input.Sidecar)
			if err != nil {
				return publication, err
			}
			side, err := s.root.Open(sideRelative)
			if err != nil {
				return publication, err
			}
			sideName := name + ".xmp"
			err = copyExclusiveBackup(ctx, handle, side, sideName, 0644)
			_ = side.Close()
			if err != nil {
				return publication, err
			}
			sidePath := filepath.Join(root, sideName)
			publication.SidecarPath = &sidePath
			if err = handle.Chtimes(sideName, time.Now(), input.ModifiedAt); err != nil {
				return publication, err
			}
		}
		if err = handle.Chtimes(name, time.Now(), input.ModifiedAt); err != nil {
			return publication, err
		}
		return publication, nil
	}
	return publication, &domain.Fault{Kind: domain.Invalid, Message: "Too many iPhone backup filename collisions"}
}

// UndoBackupPublication 在锁释放前只删除publication内本次新发布路径，不清空目录、不触碰其他候选或既有文件。
func (s *MediaFiles) UndoBackupPublication(ctx context.Context, publication domain.BackupPublication) error {
	var result error
	paths := []string{publication.OriginalPath}
	if publication.SidecarPath != nil {
		paths = append(paths, *publication.SidecarPath)
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(result, err)
		}
		err := os.Remove(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}
	return result
}
