package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// WorkerStorageBootstrap 保留原StorageService启动职责；返回实际媒体根供后续路径组件装配，不修改共享全局配置。
type WorkerStorageBootstrap struct {
	store   ports.WorkerStorageBootstrapStore
	files   ports.WorkerStorageBootstrapFiles
	options ports.WorkerStorageBootstrapOptions
	clock   func() time.Time
}

// WorkerStorageBootstrapEnvironment 保留原始媒体环境与原非空即忽略挂载错误的开关语义，不使用共享Config默认/data。
func WorkerStorageBootstrapEnvironment() ports.WorkerStorageBootstrapOptions {
	return ports.WorkerStorageBootstrapOptions{MediaLocation: os.Getenv("IMMICH_MEDIA_LOCATION"), IgnoreMountCheckErrors: os.Getenv("IMMICH_IGNORE_MOUNT_CHECK_ERRORS") != ""}
}

// NewWorkerStorageBootstrap 借用真实存储与文件能力，构造不写标记、不启动迁移；clock=nil使用当前时间。
func NewWorkerStorageBootstrap(store ports.WorkerStorageBootstrapStore, files ports.WorkerStorageBootstrapFiles, options ports.WorkerStorageBootstrapOptions, clock func() time.Time) (*WorkerStorageBootstrap, error) {
	if store == nil || files == nil {
		return nil, errors.New("storage bootstrap dependencies required")
	}
	if clock == nil {
		clock = time.Now
	}
	return &WorkerStorageBootstrap{store, files, options, clock}, nil
}

// storageBootstrapTruthy 沿原私有JSON布尔门槛判断已启用标记，保留非零/非空历史值，不机械清除未知字段。
func storageBootstrapTruthy(raw json.RawMessage) bool {
	switch string(raw) {
	case "", "null", "false", "\"\"":
		return false
	}
	if len(raw) > 0 && (raw[0] == '-' || raw[0] >= '0' && raw[0] <= '9') {
		number, err := strconv.ParseFloat(string(raw), 64)
		return err != nil || number != 0
	}
	return true
}

// DetectStorageBootstrapLocation 保留原候选顺序与唯一命中规则；现有Config默认/data不能替代原始环境值。
func (s *WorkerStorageBootstrap) DetectStorageBootstrapLocation(ctx context.Context) (string, error) {
	if s.options.MediaLocation != "" {
		return s.options.MediaLocation, nil
	}
	found := []string{}
	for _, candidate := range []string{"/data", "/usr/src/app/upload"} {
		exists, err := s.files.StorageBootstrapExists(ctx, candidate)
		if err != nil {
			return "", err
		}
		if exists {
			found = append(found, candidate)
		}
	}
	if len(found) == 1 {
		return found[0], nil
	}
	return "/usr/src/app/upload", nil
}

// Bootstrap 完成300挂载检查后再在700锁中检测/迁移四表路径；失败不返回可继续启动的根。
func (s *WorkerStorageBootstrap) Bootstrap(ctx context.Context) (string, error) {
	current, err := s.DetectStorageBootstrapLocation(ctx)
	if err != nil {
		return "", err
	}
	err = s.store.WithWorkerStorageBootstrapLock(ctx, 300, func(session ports.WorkerStorageBootstrapSession) error {
		return s.storageBootstrapMounts(ctx, session, current)
	})
	if err != nil {
		return "", err
	}
	err = s.store.WithWorkerStorageBootstrapLock(ctx, 700, func(session ports.WorkerStorageBootstrapSession) error {
		samples, e := session.StorageBootstrapSamples(ctx)
		if e != nil {
			return e
		}
		raw, e := session.StorageBootstrapMetadata(ctx, "MediaLocation")
		if e != nil {
			return e
		}
		var saved struct {
			Location string `json:"location"`
		}
		if len(raw) > 0 && string(raw) != "null" {
			if e = json.Unmarshal(raw, &saved); e != nil {
				return e
			}
		}
		if len(samples) > 0 {
			previous := saved.Location
			if previous == "" && s.options.MediaLocation != "" {
				previous = current
			}
			if previous == "" {
				previous = "/usr/src/app/upload"
				if strings.HasPrefix(samples[0], "upload/") {
					previous = "upload"
				}
			}
			if previous != current {
				if !strings.HasPrefix(samples[0], previous) {
					return errors.New("Detected an inconsistent media location. For more information, see https://docs.immich.app/errors#inconsistent-media-location")
				}
				slog.Warn("Detected media location change; migrating database file paths", "previous", previous, "current", current)
				if e = session.MigrateStorageBootstrapPaths(ctx, previous, current); e != nil {
					return e
				}
			}
		}
		if saved.Location != current {
			raw, e = json.Marshal(struct {
				Location string `json:"location"`
			}{current})
			if e != nil {
				return e
			}
			return session.SetStorageBootstrapMetadata(ctx, "MediaLocation", raw)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return current, nil
}

// storageBootstrapMounts 保留原首次建立/EEXIST重入/读写验证与整轮成功后保存flags，忽略错误开关仅作用于挂载阶段。
func (s *WorkerStorageBootstrap) storageBootstrapMounts(ctx context.Context, session ports.WorkerStorageBootstrapSession, root string) error {
	raw, err := session.StorageBootstrapMetadata(ctx, "system-flags")
	if err != nil {
		return err
	}
	flags := map[string]json.RawMessage{}
	if storageBootstrapTruthy(raw) {
		if err = json.Unmarshal(raw, &flags); err != nil {
			return err
		}
	}
	checks := map[string]json.RawMessage{}
	if storageBootstrapTruthy(flags["mountChecks"]) {
		if err = json.Unmarshal(flags["mountChecks"], &checks); err != nil {
			return err
		}
	}
	updated := false
	err = func() error {
		for _, folder := range []string{"encoded-video", "library", "upload", "profile", "thumbs", "backups"} {
			marker := filepath.Join(root, folder, ".immich")
			external := "<UPLOAD_LOCATION>/" + folder + "/.immich"
			docs := "Please see https://docs.immich.app/administration/system-integrity#folder-checks for more information."
			content := []byte(strconv.FormatInt(s.clock().UnixMilli(), 10))
			if !storageBootstrapTruthy(checks[folder]) {
				if e := s.files.CreateStorageBootstrapMount(ctx, marker, content); e != nil {
					if !errors.Is(e, fs.ErrExist) {
						return fmt.Errorf("Failed to create \"%s - %s\"", external, docs)
					}
				}
			}
			if e := s.files.ReadStorageBootstrapMount(ctx, marker); e != nil {
				return fmt.Errorf("Failed to read: \"%s (%s) - %s\"", external, marker, docs)
			}
			if e := s.files.WriteStorageBootstrapMount(ctx, marker, []byte(strconv.FormatInt(s.clock().UnixMilli(), 10))); e != nil {
				return fmt.Errorf("Failed to write \"%s - %s\"", external, docs)
			}
			if !storageBootstrapTruthy(checks[folder]) {
				checks[folder] = json.RawMessage("true")
				updated = true
			}
		}
		if updated {
			encoded, e := json.Marshal(checks)
			if e != nil {
				return e
			}
			flags["mountChecks"] = encoded
			encoded, e = json.Marshal(flags)
			if e != nil {
				return e
			}
			return session.SetStorageBootstrapMetadata(ctx, "system-flags", encoded)
		}
		return nil
	}()
	if err != nil && s.options.IgnoreMountCheckErrors {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Error("Ignoring mount folder errors", "error", err)
		return nil
	}
	return err
}
