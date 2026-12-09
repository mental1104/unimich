package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"syscall"
)

// WorkerFileMigration 迁移原三个文件作业；文件移动/路径写入/恢复记录各自提交，不触碰原片。
type WorkerFileMigration struct {
	store  ports.WorkerMigrationStore
	config ports.WorkerMigrationConfig
	jobs   ports.WorkerMigrationJobs
	files  ports.WorkerMigrationFiles
	paths  ports.WorkerMediaPaths
}

// NewWorkerFileMigration 借用全部依赖，不创建目录或消费默认停用的migration队列。
func NewWorkerFileMigration(store ports.WorkerMigrationStore, config ports.WorkerMigrationConfig, jobs ports.WorkerMigrationJobs, files ports.WorkerMigrationFiles, paths ports.WorkerMediaPaths) *WorkerFileMigration {
	return &WorkerFileMigration{store, config, jobs, files, paths}
}

// WorkerMigrationPolicy 在ctx下读取完整共享配置，仅投影三种已配置格式；cached=false强制刷新。
func (s *ServerInfo) WorkerMigrationPolicy(ctx context.Context, cached bool) (ports.WorkerMigrationPolicy, error) {
	v, err := s.WorkerConfiguration(ctx, cached)
	if err != nil {
		return ports.WorkerMigrationPolicy{}, err
	}
	a, x := configValue(v, "image", "fullsize", "format").(string)
	b, y := configValue(v, "image", "preview", "format").(string)
	c, z := configValue(v, "image", "thumbnail", "format").(string)
	if !x || !y || !z {
		return ports.WorkerMigrationPolicy{}, errors.New("invalid worker image migration configuration")
	}
	return ports.WorkerMigrationPolicy{Fullsize: a, Preview: b, Thumbnail: c}, nil
}

// HandleWorkerJob 在ctx下保留原批量/资产/人物路由；未知任务报错，批量不额外读取无关配置。
func (s *WorkerFileMigration) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "migration" {
		return "", errors.New("unsupported file migration queue")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if job.Name == "FileMigrationQueueAll" {
		return s.queueAll(ctx)
	}
	var data struct{ ID, OwnerID, PersonGroupID string }
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	switch job.Name {
	case "AssetFileMigration":
		policy, err := s.config.WorkerMigrationPolicy(ctx, true)
		if err != nil {
			return "", err
		}
		asset, err := s.store.WorkerMigrationAsset(ctx, data.ID)
		if err != nil {
			return "", err
		}
		if asset == nil {
			return domain.WorkerJobFailed, nil
		}
		for _, kind := range []struct{ kind, format string }{{"fullsize", policy.Fullsize}, {"preview", policy.Preview}, {"thumbnail", policy.Thumbnail}, {"encoded_video", ""}} {
			old := ""
			for _, file := range asset.Files {
				if file.Type == kind.kind && !file.IsEdited {
					old = file.Path
					break
				}
			}
			next := s.paths.WorkerImagePath(asset.ID, asset.OwnerID, kind.kind, kind.format, false)
			if kind.kind == "encoded_video" {
				next = s.paths.WorkerEncodedVideoPath(asset.ID, asset.OwnerID)
			}
			if err := s.move(ctx, asset.ID, "", kind.kind, old, next); err != nil {
				return "", err
			}
		}
	case "PersonFileMigration":
		person, err := s.store.WorkerMigrationPerson(ctx, data.OwnerID, data.PersonGroupID)
		if err != nil {
			return "", err
		}
		if person == nil {
			return domain.WorkerJobFailed, nil
		}
		if err = s.move(ctx, person.PersonGroupID, person.OwnerID, "face", person.ThumbnailPath, s.paths.WorkerPersonThumbnailPath(person.PersonGroupID, person.OwnerID)); err != nil {
			return "", err
		}
	default:
		return "", errors.New("unsupported file migration job")
	}
	return domain.WorkerJobSuccess, ctx.Err()
}

// queueAll 在仅当前active且无waiting时先清两类空目录，然后按1000批次原顺序生成资产与人物作业。
func (s *WorkerFileMigration) queueAll(ctx context.Context) (domain.WorkerJobOutcome, error) {
	active, waiting, err := s.jobs.WorkerMigrationJobCounts(ctx)
	if err != nil {
		return "", err
	}
	if active == 1 && waiting == 0 {
		for _, folder := range []string{"thumbs", "encoded-video"} {
			if err = s.files.RemoveWorkerEmptyDirectories(ctx, s.paths.WorkerMediaFolder(folder)); err != nil {
				return "", err
			}
		}
	}
	assets := make([]string, 0, 1000)
	for id, err := range s.store.WorkerMigrationAssets(ctx) {
		if err != nil {
			return "", err
		}
		assets = append(assets, id)
		if len(assets) == 1000 {
			if err = s.jobs.QueueWorkerMigrationAssets(ctx, assets); err != nil {
				return "", err
			}
			assets = make([]string, 0, 1000)
		}
	}
	if len(assets) > 0 {
		if err = s.jobs.QueueWorkerMigrationAssets(ctx, assets); err != nil {
			return "", err
		}
	}
	people := make([]ports.WorkerMigrationPerson, 0, 1000)
	for person, err := range s.store.WorkerMigrationPeople(ctx) {
		if err != nil {
			return "", err
		}
		people = append(people, person)
		if len(people) == 1000 {
			if err = s.jobs.QueueWorkerMigrationPeople(ctx, people); err != nil {
				return "", err
			}
			people = make([]ports.WorkerMigrationPerson, 0, 1000)
		}
	}
	if len(people) > 0 {
		if err = s.jobs.QueueWorkerMigrationPeople(ctx, people); err != nil {
			return "", err
		}
	}
	return domain.WorkerJobSuccess, ctx.Err()
}

// verify 在ctx下按原先旧/新stat再配置的顺序验证派生文件长度；原片checksum迁移不属于这三个任务。
func (s *WorkerFileMigration) verify(ctx context.Context, old, next string) (bool, error) {
	a, err := s.files.StatWorkerFile(ctx, old)
	if err != nil {
		return false, err
	}
	b, err := s.files.StatWorkerFile(ctx, next)
	if err != nil {
		return false, err
	}
	if a.Size != b.Size {
		return false, nil
	}
	_, err = s.config.WorkerMigrationPolicy(ctx, true)
	return err == nil, err
}

// move 保留原StorageCore恢复、rename警告返回、EXDEV复制验证和独立保存路径/删日志的提交边界。
// entity/owner/type标识明确派生文件，old/new为数据库快照/原路径算法；禁止在此把请求扩展成原片移动。
func (s *WorkerFileMigration) move(ctx context.Context, entity, owner, kind, old, next string) error {
	if old == "" || old == next {
		return nil
	}
	if err := s.files.EnsureWorkerFolders(ctx, next); err != nil {
		return err
	}
	record, err := s.store.WorkerMigrationRecord(ctx, entity, kind)
	if err != nil {
		return err
	}
	if record != nil {
		hasOld, err := s.files.WorkerMigrationExists(ctx, record.OldPath)
		if err != nil {
			return err
		}
		hasNew, err := s.files.WorkerMigrationExists(ctx, record.NewPath)
		if err != nil {
			return err
		}
		actual := ""
		if hasOld {
			actual = record.OldPath
		} else if hasNew {
			actual = record.NewPath
		}
		if actual == "" {
			slog.Warn("Unable to complete move: both paths are missing")
			return nil
		}
		if actual == record.NewPath {
			ok, err := s.verify(ctx, record.OldPath, record.NewPath)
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
		created, err := s.store.CreateWorkerMigrationRecord(ctx, entity, kind, old, next)
		if err != nil {
			return err
		}
		record = &created
	}
	if record.OldPath != next {
		if err := s.files.RenameWorkerFile(ctx, record.OldPath, next); err != nil {
			if !errors.Is(err, syscall.EXDEV) {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				slog.Warn("Unable to rename migrated file", "error", err)
				return nil
			}
			if err = s.files.CopyWorkerFile(ctx, record.OldPath, next); err != nil {
				return err
			}
			ok, err := s.verify(ctx, record.OldPath, next)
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
	if kind == "face" {
		if owner != "" {
			if err = s.store.SaveWorkerMigrationPersonPath(ctx, owner, entity, next); err != nil {
				return err
			}
		}
	} else {
		if err = s.store.SaveWorkerMigrationAssetPath(ctx, entity, kind, next); err != nil {
			return err
		}
	}
	return s.store.DeleteWorkerMigrationRecord(ctx, record.ID)
}
