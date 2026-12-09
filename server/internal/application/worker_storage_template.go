package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerStorageTemplate 实现原两个完整主体；原片、sidecar 与恢复日志保留独立提交，队列默认禁用由角色控制。
type WorkerStorageTemplate struct {
	store    ports.WorkerStorageTemplateStore
	config   ports.WorkerStorageTemplateConfig
	files    ports.WorkerStorageTemplateFiles
	paths    ports.WorkerMediaPaths
	renderer ports.WorkerStorageTemplateRenderer
}

// NewWorkerStorageTemplate 借用依赖，构造不读取图库、不启用原默认停用队列；模板由原配置事件初始化。
func NewWorkerStorageTemplate(store ports.WorkerStorageTemplateStore, config ports.WorkerStorageTemplateConfig, files ports.WorkerStorageTemplateFiles, paths ports.WorkerMediaPaths, renderer ports.WorkerStorageTemplateRenderer) *WorkerStorageTemplate {
	return &WorkerStorageTemplate{store, config, files, paths, renderer}
}

// WorkerStorageTemplatePolicy 在 ctx 下读取共享缓存配置，不创建角色私有配置或修改持久化原始配置。
func (s *ServerInfo) WorkerStorageTemplatePolicy(ctx context.Context) (ports.WorkerStorageTemplatePolicy, error) {
	v, err := s.WorkerConfiguration(ctx, true)
	if err != nil {
		return ports.WorkerStorageTemplatePolicy{}, err
	}
	enabled, ok := configValue(v, "storageTemplate", "enabled").(bool)
	verify, ok2 := configValue(v, "storageTemplate", "hashVerificationEnabled").(bool)
	template, ok3 := configValue(v, "storageTemplate", "template").(string)
	if !ok || !ok2 || !ok3 {
		return ports.WorkerStorageTemplatePolicy{}, errors.New("invalid storage template configuration")
	}
	return ports.WorkerStorageTemplatePolicy{Enabled: enabled, HashVerification: verify, Template: template}, nil
}

// ConfigureWorkerStorageTemplate 沿原 ConfigInit/ConfigUpdate 编译缓存事件；相同模板保持原 delegate。
func (s *WorkerStorageTemplate) ConfigureWorkerStorageTemplate(ctx context.Context, template string) error {
	return s.renderer.ConfigureWorkerStorageTemplate(ctx, template)
}

// CleanupWorkerStorageTemplateAsset 在 AssetDelete 边界只清 original 恢复记录，不删除任何媒体文件。
func (s *WorkerStorageTemplate) CleanupWorkerStorageTemplateAsset(ctx context.Context, id string) error {
	return s.store.CleanWorkerStorageTemplateHistorySingle(ctx, id)
}

// HandleWorkerJob 在 ctx 下路由两个主体，配置关闭时不读候选，不能以队列禁用替代内部业务。
func (s *WorkerStorageTemplate) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "storageTemplateMigration" {
		return "", errors.New("unsupported storage template queue")
	}
	if job.Name != "StorageTemplateMigration" && job.Name != "StorageTemplateMigrationSingle" {
		return "", errors.New("unsupported storage template job")
	}
	policy, err := s.config.WorkerStorageTemplatePolicy(ctx)
	if err != nil {
		return "", err
	}
	if !policy.Enabled {
		return domain.WorkerJobSkipped, nil
	}
	if job.Name == "StorageTemplateMigrationSingle" {
		var data struct{ ID string }
		if err = json.Unmarshal(job.Data, &data); err != nil {
			return "", err
		}
		asset, err := s.store.WorkerStorageTemplateAsset(ctx, data.ID, false)
		if err != nil {
			return "", err
		}
		if asset == nil {
			return domain.WorkerJobFailed, nil
		}
		label, err := s.store.WorkerStorageTemplateUserLabel(ctx, asset.OwnerID)
		if err != nil {
			return "", err
		}
		ok, err := s.movePair(ctx, *asset, label)
		if err != nil {
			return "", err
		}
		if !ok {
			return domain.WorkerJobFailed, nil
		}
		return domain.WorkerJobSuccess, ctx.Err()
	}
	if err = s.store.CleanWorkerStorageTemplateHistory(ctx); err != nil {
		return "", err
	}
	users, err := s.store.WorkerStorageTemplateUserLabels(ctx)
	if err != nil {
		return "", err
	}
	for asset, err := range s.store.WorkerStorageTemplateAssets(ctx) {
		if err != nil {
			return "", err
		}
		if _, err = s.movePair(ctx, asset, users[asset.OwnerID]); err != nil {
			return "", err
		}
	}
	if err = s.files.RemoveWorkerEmptyDirectories(ctx, s.paths.WorkerMediaFolder("library")); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, ctx.Err()
}

// movePair 先移动静态原片，再读取包含 hidden 的关联视频；缺失视频由单项失败、批量继续的调用者决定。
func (s *WorkerStorageTemplate) movePair(ctx context.Context, asset ports.WorkerStorageTemplateAsset, label *string) (bool, error) {
	filename := asset.OriginalFileName
	if filename == "" {
		filename = asset.ID
	}
	if err := s.moveAsset(ctx, asset, label, filename, asset); err != nil {
		return false, err
	}
	if asset.LivePhotoVideoID == nil || *asset.LivePhotoVideoID == "" {
		return true, nil
	}
	motion, err := s.store.WorkerStorageTemplateAsset(ctx, *asset.LivePhotoVideoID, true)
	if err != nil {
		return false, err
	}
	if motion == nil {
		return false, nil
	}
	motionFilename := strings.TrimSuffix(filepath.Base(filename), workerStorageExtension(filename)) + workerStorageExtension(motion.OriginalPath)
	return true, s.moveAsset(ctx, *motion, label, motionFilename, asset)
}

// moveAsset 保留原按资产 420 锁及异常边界；模板路径失败回原路径，移动失败吞掉但不吞锁失败。
func (s *WorkerStorageTemplate) moveAsset(ctx context.Context, asset ports.WorkerStorageTemplateAsset, label *string, filename string, still ports.WorkerStorageTemplateAsset) error {
	if asset.IsExternal || strings.HasPrefix(asset.OriginalPath, s.paths.WorkerMediaFolder("encoded-video")) {
		return nil
	}
	return s.store.WithWorkerStorageTemplateLock(ctx, func() error {
		next := s.templatePath(ctx, asset, label, filename, still)
		if asset.FileSize == nil || *asset.FileSize == 0 || math.IsNaN(*asset.FileSize) {
			slog.Error("Asset missing exif info, skipping storage template migration", "asset_id", asset.ID)
			return nil
		}
		err := s.move(ctx, asset.ID, "original", asset.OriginalPath, next, &asset)
		if err == nil {
			for _, file := range asset.Files {
				if file.Type == "sidecar" && !file.IsEdited {
					if file.Path != "" {
						err = s.move(ctx, asset.ID, "sidecar", file.Path, next+".xmp", nil)
					}
					break
				}
			}
		}
		if err != nil {
			slog.Error("Problem applying storage template", "asset_id", asset.ID, "error", err)
		}
		return nil
	})
}

// workerStorageExtension 复现 Node extname 加原单个 dotfile 特例，避免 Go Ext 将路径中的 dotfile 当扩展名。
func workerStorageExtension(path string) string {
	base := filepath.Base(path)
	i := strings.LastIndex(base, ".")
	if i > 0 && base != ".." {
		return base[i:]
	}
	if strings.HasPrefix(path, ".") && !strings.Contains(path[1:], ".") {
		return path
	}
	return ""
}

var workerStorageDuplicate = regexp.MustCompile(`^\+[0-9]+$`)

// templatePath 按原扩展别名、相簿、相对路径与重复后缀规则计算路径；所有查询/渲染/探测异常返回源路径。
func (s *WorkerStorageTemplate) templatePath(ctx context.Context, asset ports.WorkerStorageTemplateAsset, label *string, filename string, still ports.WorkerStorageTemplateAsset) string {
	next, err := s.resolveTemplatePath(ctx, asset, label, filename, still)
	if err != nil {
		slog.Error("Unable to get template path", "asset_id", asset.ID, "error", err)
		return asset.OriginalPath
	}
	return next
}

// resolveTemplatePath 的 album 元数据仅按原 raw includes 标志读取，视频使用 still 的日期及相簿身份。
func (s *WorkerStorageTemplate) resolveTemplatePath(ctx context.Context, asset ports.WorkerStorageTemplateAsset, label *string, filename string, still ports.WorkerStorageTemplateAsset) (string, error) {
	extension := strings.TrimPrefix(workerStorageExtension(asset.OriginalPath), ".")
	name := strings.TrimSuffix(filepath.Base(filename), workerStorageExtension(filename))
	name = strings.TrimSuffix(filepath.Base(name), "."+extension)
	extension = strings.ToLower(extension)
	aliases := map[string]string{"jpeg": "jpg", "jpe": "jpg", "tif": "tiff", "3gpp": "3gp", "mpeg": "mpg", "mpe": "mpg", "m2ts": "mts", "m2t": "mts"}
	if v, ok := aliases[extension]; ok {
		extension = v
	}
	owner := asset.OwnerID
	if label != nil && *label != "" {
		owner = *label
	}
	root := filepath.Join(s.paths.WorkerMediaFolder("library"), owner)
	if strings.HasSuffix(owner, "/") && root != "/" {
		root += "/"
	}
	input := ports.WorkerStorageTemplateRenderInput{Asset: still, Filename: name, Extension: extension}
	albumNeeded, datesNeeded := s.renderer.WorkerStorageTemplateNeedsAlbum()
	if albumNeeded {
		album, err := s.store.WorkerStorageTemplateAlbum(ctx, still.OwnerID, still.ID)
		if err != nil {
			return "", err
		}
		if album != nil {
			if album.Name != "" {
				input.AlbumName = &album.Name
			}
			if datesNeeded {
				input.AlbumStartDate, input.AlbumEndDate, err = s.store.WorkerStorageTemplateAlbumDates(ctx, album.ID)
				if err != nil {
					return "", err
				}
			}
		}
	}
	rendered, err := s.renderer.RenderWorkerStorageTemplate(ctx, input)
	if err != nil {
		return "", err
	}
	full := filepath.Join(root, rendered)
	// Node normalize 保留末尾分隔符；空 filename 不能把目录目标改成同级文件。
	if (strings.HasSuffix(rendered, "/") || (rendered == "" && strings.HasSuffix(root, "/"))) && full != "/" {
		full += "/"
	}
	relative, err := filepath.Rel(root, full)
	if err != nil {
		return "", err
	}
	if relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return asset.OriginalPath, nil
	}
	destination := full + "." + extension
	if asset.OriginalPath == destination {
		return asset.OriginalPath, nil
	}
	if strings.HasPrefix(asset.OriginalPath, full) && strings.HasSuffix(asset.OriginalPath, "."+extension) {
		suffix := strings.TrimSuffix(strings.TrimPrefix(asset.OriginalPath, full), "."+extension)
		if workerStorageDuplicate.MatchString(suffix) {
			return asset.OriginalPath, nil
		}
	}
	for i := 1; ; i++ {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		exists, err := s.files.WorkerMigrationExists(ctx, destination)
		if err != nil {
			return "", err
		}
		if !exists {
			return destination, nil
		}
		destination = full + "+" + strconv.Itoa(i) + "." + extension
	}
}

// verify 先读取旧新 stat，再读取共享配置；原片按预期大小和可选 SHA1，sidecar 只比较真实大小。
func (s *WorkerStorageTemplate) verify(ctx context.Context, old, next string, asset *ports.WorkerStorageTemplateAsset) (bool, error) {
	a, err := s.files.StatWorkerFile(ctx, old)
	if err != nil {
		return false, err
	}
	b, err := s.files.StatWorkerFile(ctx, next)
	if err != nil {
		return false, err
	}
	expected := float64(a.Size)
	if asset != nil && asset.FileSize != nil {
		expected = *asset.FileSize
	}
	if float64(b.Size) != expected {
		return false, nil
	}
	policy, err := s.config.WorkerStorageTemplatePolicy(ctx)
	if err != nil {
		return false, err
	}
	if asset != nil && policy.HashVerification {
		hash, err := s.files.HashWorkerStorageTemplateFile(ctx, next)
		if err != nil {
			return false, err
		}
		return bytes.Equal(hash, asset.Checksum), nil
	}
	return true, nil
}

// move 沿原恢复日志、EXDEV 校验、保留文件时间与独立 SQL 提交；非 EXDEV rename 失败只警告并保留日志。
func (s *WorkerStorageTemplate) move(ctx context.Context, id, kind, old, next string, asset *ports.WorkerStorageTemplateAsset) error {
	if old == "" || old == next {
		return nil
	}
	if err := s.files.EnsureWorkerFolders(ctx, next); err != nil {
		return err
	}
	record, err := s.store.WorkerMigrationRecord(ctx, id, kind)
	if err != nil {
		return err
	}
	if record != nil {
		a, err := s.files.WorkerMigrationExists(ctx, record.OldPath)
		if err != nil {
			return err
		}
		b, err := s.files.WorkerMigrationExists(ctx, record.NewPath)
		if err != nil {
			return err
		}
		actual := ""
		if a {
			actual = record.OldPath
		} else if b {
			actual = record.NewPath
		}
		if actual == "" {
			slog.Warn("Unable to complete move: both paths are missing")
			return nil
		}
		if actual == record.NewPath {
			ok, err := s.verify(ctx, record.OldPath, record.NewPath, asset)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
		}
		updated, err := s.store.UpdateWorkerMigrationRecord(ctx, record.ID, actual, next)
		if err != nil {
			return err
		}
		record = &updated
	} else {
		created, err := s.store.CreateWorkerMigrationRecord(ctx, id, kind, old, next)
		if err != nil {
			return err
		}
		record = &created
	}
	if kind == "original" && asset == nil {
		slog.Warn("Missing asset information for original migration")
		return nil
	}
	if record.OldPath != next {
		if err = s.files.RenameWorkerFile(ctx, record.OldPath, next); err != nil {
			if !errors.Is(err, syscall.EXDEV) {
				slog.Warn("Unable to rename migrated original", "error", err)
				return nil
			}
			if err = s.files.CopyWorkerFile(ctx, record.OldPath, next); err != nil {
				return err
			}
			ok, err := s.verify(ctx, record.OldPath, next, asset)
			if err != nil {
				return err
			}
			if !ok {
				return s.files.UnlinkWorkerFile(ctx, next)
			}
			stat, err := s.files.StatWorkerFile(ctx, record.OldPath)
			if err != nil {
				return err
			}
			if err = s.files.SetWorkerFileTimes(ctx, next, stat.AccessTime, stat.ModTime); err != nil {
				return err
			}
			if err = s.files.UnlinkWorkerFile(ctx, record.OldPath); err != nil {
				slog.Warn("Unable to delete untracked migrated source", "error", err)
			}
		}
	}
	if err = s.store.SaveWorkerStorageTemplatePath(ctx, id, kind, next); err != nil {
		return err
	}
	return s.store.DeleteWorkerMigrationRecord(ctx, record.ID)
}

// ValidateWorkerStorageTemplate 在配置提交前执行原示例验证，不改变已编译模板或当前共享配置。
func (s *WorkerStorageTemplate) ValidateWorkerStorageTemplate(ctx context.Context, template string) error {
	return s.renderer.ValidateWorkerStorageTemplate(ctx, template)
}
