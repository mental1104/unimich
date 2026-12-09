package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// workerEnvironment 读取工具/目录配置；fallback仅用于未配置，不改变原业务启停开关。
func workerEnvironment(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// completeWorkerOptions 映射原生产环境到完整角色，保留安装身份、目录watch和自定义队列开关。
// vectors为本数据库共享状态；返回值仅保存配置，不访问媒体或启动消费者。
func completeWorkerOptions(vectors *postgres.WorkerVectorState, extension string) workerRoleOptions {
	exif := workerEnvironment("UNIMICH_WORKER_EXIFTOOL", "/usr/local/lib/unimich-exiftool/exiftool")
	options := workerRoleOptions{
		Standard: workerStandardOptions{
			Metadata: metadataWorkerOptions{ExifTool: exif, FFprobe: workerEnvironment("UNIMICH_WORKER_FFPROBE", "/usr/bin/ffprobe"), GeoTZIndex: workerEnvironment("UNIMICH_WORKER_GEOTZ_INDEX", "/build/geotz/timezones-1970.geojson.index.json"), GeoTZData: workerEnvironment("UNIMICH_WORKER_GEOTZ_DATA", "/build/geotz/timezones-1970.geojson.geo.dat")},
			Media:    workerMediaTools{Image: workerEnvironment("UNIMICH_WORKER_IMAGE", "/usr/local/bin/unimich-profile-image"), ExifTool: exif, FFmpeg: workerEnvironment("UNIMICH_WORKER_FFMPEG", "/usr/bin/ffmpeg"), Temporary: os.TempDir(), ProcessInvalid: os.Getenv("IMMICH_PROCESS_INVALID_IMAGES") == "true"},
			Indices:  workerVectorDependencies{Extension: extension, CLIPProbes: vectors.CLIPProbes, FaceProbes: vectors.FaceProbes, WaitCLIPDimension: vectors.WaitCLIPDimension, ResetCLIPProbes: vectors.ResetCLIPProbes},
			Library:  ports.WorkerLibraryOptions{FingerprintScanDisabled: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_FINGERPRINT_SCAN") == "false", ContentHashIndex: os.Getenv("IMMICH_EXTERNAL_CONTENT_HASH_INDEX") == "true", ContentHashPublish: os.Getenv("IMMICH_EXTERNAL_CONTENT_HASH_SYNC") == "true", ManualScanOnly: os.Getenv("IMMICH_FORK_LIBRARY_SCAN_MODE") == "manual", DirectoryRoot: os.Getenv("IMMICH_FORK_LIBRARY_WATCH_ROOT"), DirectoryRootsSetting: os.Getenv("IMMICH_FORK_LIBRARY_WATCH_ROOTS"), DirectoryStateRoot: os.Getenv("IMMICH_FORK_LIBRARY_WATCH_STATE_DIR")},
		},
		TimelineEnabled: os.Getenv("IMMICH_FORK_TIMELINE_DATE_FREEZE_ENABLED") != "false", TimelineBackupRoot: workerEnvironment("IMMICH_FORK_TIMELINE_DATE_BACKUP_ROOT", "/data/backups/timeline-date-freeze"),
		References: WorkerIphoneReferencesOptions{ExifTool: exif, Role: "microservices", Enabled: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_AUTO_REFERENCES") == "true", SessionID: os.Getenv("IMMICH_FORK_IPHONE_BACKUP_REFERENCE_SESSION_ID")},
		PluginCore: workerEnvironment("UNIMICH_WORKER_PLUGIN_CORE", "/build/plugins/immich-plugin-core"), PluginExternal: os.Getenv("IMMICH_PLUGINS_INSTALL_FOLDER"), PluginDevelopment: os.Getenv("IMMICH_ENV") == "development", PluginExternalAllowed: os.Getenv("IMMICH_ALLOW_EXTERNAL_PLUGINS") == "true",
	}
	if v, ok := os.LookupEnv("IMMICH_FORK_IPHONE_BACKUP_CONCURRENCY"); ok {
		options.FingerprintConcurrency = &v
	}
	return options
}

// runCompleteWorkerLease 在既有安装上接管全部后台职责，不自动升级扩展、重建索引或执行历史DDL。
// lease/pool/client/bus/metrics/text均由外层拥有；维护时Abort并等实际退出，普通信号排空后释放资源。
func runCompleteWorkerLease(ctx context.Context, cfg config.Config, lease *postgres.WorkerLease, pool *pgxpool.Pool, client *redis.Client, bus *events.ConfigBus, metrics ports.WorkerJobEvents, text ports.RawPairingText, status *workerState) (err error) {
	status.set("initializing", false)
	var extension string
	if err = pool.QueryRow(ctx, "SELECT extname FROM pg_extension WHERE extname IN ('vchord','vector') ORDER BY (extname='vchord') DESC LIMIT 1").Scan(&extension); err != nil {
		return errors.New("Go worker requires initialized vector database")
	}
	vectors, err := postgres.NewWorkerVectorState(pool, extension)
	if err != nil {
		return err
	}
	// 接管不允许悄悄触发路径迁移；位置不一致时拒绝启动，保留既有资产及安装信息。
	var raw []byte
	if err = pool.QueryRow(ctx, "SELECT COALESCE((SELECT value FROM system_metadata WHERE key='MediaLocation'),'null'::jsonb)").Scan(&raw); err != nil {
		return err
	}
	var location struct {
		Location string `json:"location"`
	}
	if err = json.Unmarshal(raw, &location); err != nil {
		return err
	}
	if location.Location != "" && filepath.Clean(location.Location) != filepath.Clean(cfg.MediaLocation) {
		return errors.New("worker media location differs from existing installation")
	}
	boot, err := application.NewWorkerStorageBootstrap(postgres.NewWorkerStorageBootstrapStore(pool), storage.WorkerStorageBootstrapFiles{}, application.WorkerStorageBootstrapEnvironment(), time.Now)
	if err != nil {
		return err
	}
	if _, err = boot.Bootstrap(ctx); err != nil {
		return err
	}
	if err = bootstrapWorkerMetadata(ctx, cfg, pool); err != nil {
		return err
	}
	role, err := newWorkerRole(ctx, cfg, pool, client, bus, metrics, text, vectors, completeWorkerOptions(vectors, extension))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, role.Close()) }()
	child, stop := context.WithCancel(ctx)
	defer stop()
	if err = role.Start(child, pool); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- role.Run(child) }()
	status.set("running", true)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			status.set("stopping", false)
			stop()
			err = <-done
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		case err = <-done:
			if ctx.Err() != nil && errors.Is(err, context.Canceled) {
				return nil
			}
			if err == nil {
				return errors.New("complete worker stopped unexpectedly")
			}
			return err
		case <-ticker.C:
			check, cancel := context.WithTimeout(context.Background(), time.Second)
			available, e := lease.Check(check)
			cancel()
			if e != nil || !available {
				status.set("maintenance-paused", false)
				role.Abort()
				stop()
				_ = <-done
				return nil
			}
		}
	}
}
