package application

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"net/url"
)

//go:embed serverdata/defaults.json
var serverDefaults []byte

// ServerEnvironment 是公开配置默认值及构建身份需要的非秘密环境，不能从数据库配置推断运行时工具版本。
type ServerEnvironment struct {
	MachineLearningEnabled, SetupAllowed bool
	MachineLearningURL                   string
	LogLevel                             string
	BuildMetadata                        map[string]string
	Versions                             ports.ServerVersionReader
}

// RequireSetupAvailable 在ctx下先检查显式初始化开关，再查询有效管理员；禁用时不访问数据库，与原setup门禁同序。
func (s *ServerInfo) RequireSetupAvailable(ctx context.Context) error {
	if !s.environment.SetupAllowed {
		return fault(domain.Invalid, "Admin setup is not available")
	}
	has, err := s.store.HasAdmin(ctx)
	if err != nil {
		return err
	}
	if has {
		return fault(domain.Invalid, "Admin setup is not available")
	}
	return nil
}

// serverData 是编译时冻结的源默认配置、可见字段树和 MIME 列表，非运行期参考 API 响应。
type serverData struct {
	Schema                 *configSchema
	Models                 []string
	StorageOptions         map[string][]string
	Defaults, Public, User map[string]any
	Media                  map[string][]string
}

// ServerInfo 组织发现、配置读取与管理写入；每次读取差异配置，更新后通知原 worker，不缓存私人值。
type ServerInfo struct {
	workerConfiguration workerConfigurationState
	store               ports.ServerInfoStore
	events              ports.ServerConfigEvents
	disk                ports.ServerDisk
	file                ports.ServerConfigFile
	environment         ServerEnvironment
	data                serverData
}

// NewServerInfo 为 store/disk/file/environment/events 装配用例；file 为 nil 时读写数据库，events 负责外部校验和发布。
func NewServerInfo(store ports.ServerInfoStore, disk ports.ServerDisk, file ports.ServerConfigFile, environment ServerEnvironment, events ports.ServerConfigEvents) (*ServerInfo, error) {
	var data serverData
	if e := json.Unmarshal(serverDefaults, &data); e != nil {
		return nil, e
	}
	// Fork 队列仅扩展管理员配置；旧版客户端可以省略这两个字段。
	jobs := data.Defaults["job"].(map[string]any)
	properties := data.Schema.Defs["AdminConfigJobDto"].Properties
	jobs["nikonPairing"] = map[string]any{"concurrency": float64(1)}
	properties["nikonPairing"] = properties["thumbnailGeneration"]
	// 日期固化默认使用全局上限，允许下调本地执行槽。
	jobs["timelineDate"] = map[string]any{"concurrency": float64(domain.TimelineDateMaxConcurrency)}
	minDate, maxDate := float64(1), float64(domain.TimelineDateMaxConcurrency)
	properties["timelineDate"] = &configSchema{Type: "object", Required: []string{"concurrency"}, Properties: map[string]*configSchema{"concurrency": {Type: "integer", Minimum: &minDate, Maximum: &maxDate}}}
	ml := data.Defaults["machineLearning"].(map[string]any)
	ml["enabled"] = environment.MachineLearningEnabled
	ml["urls"] = []any{environment.MachineLearningURL}
	return &ServerInfo{events: events, store: store, disk: disk, file: file, environment: environment, data: data}, nil
}

// mergeConfig 将 override 的叶值叠入 base；数组按完整值替换，保留源 getKeysDeep 对空对象的忽略规则。
func mergeConfig(base map[string]any, override map[string]any) {
	for key, value := range override {
		if nested, ok := value.(map[string]any); ok {
			target, ok := base[key].(map[string]any)
			if !ok {
				target = map[string]any{}
				base[key] = target
			}
			mergeConfig(target, nested)
		} else {
			base[key] = value
		}
	}
}

// configValue 读取 config 中的逐级 path；未知/缺失配置返回 nil，不触发类型断言 panic。
func configValue(config map[string]any, path ...string) any {
	var value any = config
	for _, key := range path {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}
	return value
}

// configProjection 用 shape 的叶字段递归挑选 config，返回新对象，不暴露管理员字段。
func configProjection(config, shape map[string]any) map[string]any {
	result := map[string]any{}
	for key, value := range shape {
		if nested, ok := value.(map[string]any); ok {
			current, _ := config[key].(map[string]any)
			result[key] = configProjection(current, nested)
		} else {
			result[key] = config[key]
		}
	}
	return result
}

// Configuration 在 ctx 下返回 visibility 的当前配置或 defaults 原值；仅当前配置执行原 codec/domain/passkey 修正。
func (s *ServerInfo) Configuration(ctx context.Context, visibility string, defaults bool) (map[string]any, error) {
	encoded, e := json.Marshal(s.data.Defaults)
	if e != nil {
		return nil, e
	}
	var config map[string]any
	if e = json.Unmarshal(encoded, &config); e != nil {
		return nil, e
	}
	if !defaults {
		var raw json.RawMessage
		if s.file != nil {
			raw, e = s.file.ReadServerConfig(ctx)
		} else {
			raw, e = s.store.ServerMetadata(ctx, "system-config")
		}
		if e != nil {
			return nil, e
		}
		if len(raw) > 0 {
			var overrides map[string]any
			if e = json.Unmarshal(raw, &overrides); e != nil {
				return nil, e
			}
			mergeConfig(config, overrides)
		}
		if domainName, ok := configValue(config, "server", "externalDomain").(string); ok && domainName != "" {
			u, err := url.Parse(domainName)
			if err != nil || u.Scheme == "" || u.Host == "" {
				return nil, fmt.Errorf("invalid external domain")
			}
			authority := u.Host
			if u.User != nil {
				if password, ok := u.User.Password(); ok && u.User.Username() != "" && password != "" {
					authority = u.User.String() + "@" + authority
				}
			}
			config["server"].(map[string]any)["externalDomain"] = u.Scheme + "://" + authority
		}
		for _, pair := range [][2]string{{"targetVideoCodec", "acceptedVideoCodecs"}, {"targetAudioCodec", "acceptedAudioCodecs"}} {
			ffmpeg := config["ffmpeg"].(map[string]any)
			target := ffmpeg[pair[0]]
			items, _ := ffmpeg[pair[1]].([]any)
			found := false
			for _, item := range items {
				if item == target {
					found = true
				}
			}
			if !found {
				ffmpeg[pair[1]] = append(items, target)
			}
		}
		config["passkey"].(map[string]any)["enabled"] = false
	}
	switch visibility {
	case "public":
		return configProjection(config, s.data.Public), nil
	case "user":
		return configProjection(config, s.data.User), nil
	default:
		return configProjection(config, s.data.Defaults), nil
	}
}

// Features 在 ctx 下投影当前功能配置，沿用源 ML 总开关与子开关的组合；不宣称 Go 已实现这些业务。
func (s *ServerInfo) Features(ctx context.Context) (map[string]any, error) {
	c, e := s.Configuration(ctx, "admin", false)
	if e != nil {
		return nil, e
	}
	flag := func(path ...string) bool { return configValue(c, path...) == true }
	ml := flag("machineLearning", "enabled")
	return map[string]any{"smartSearch": ml && flag("machineLearning", "clip", "enabled"), "facialRecognition": ml && flag("machineLearning", "facialRecognition", "enabled"), "duplicateDetection": ml && flag("machineLearning", "clip", "enabled") && flag("machineLearning", "duplicateDetection", "enabled"), "ocr": ml && flag("machineLearning", "ocr", "enabled"), "map": flag("map", "enabled"), "backups": flag("backup", "beta"), "reverseGeocoding": flag("reverseGeocoding", "enabled"), "importFaces": flag("metadata", "faces", "import"), "sidecar": true, "search": true, "trash": flag("trash", "enabled"), "oauth": flag("oauth", "enabled"), "oauthAutoLaunch": flag("oauth", "autoLaunch"), "passwordLogin": flag("passwordLogin", "enabled"), "configFile": s.file != nil, "email": flag("notifications", "smtp", "enabled"), "realtimeTranscoding": flag("ffmpeg", "realtime", "enabled")}, nil
}

// LegacyConfig 在 ctx 下读取旧公开配置与初始化/引导状态，不向匿名调用者返回管理员配置。
func (s *ServerInfo) LegacyConfig(ctx context.Context) (map[string]any, error) {
	c, e := s.Configuration(ctx, "admin", false)
	if e != nil {
		return nil, e
	}
	has, e := s.store.HasAdmin(ctx)
	if e != nil {
		return nil, e
	}
	onboarding, e := s.Metadata(ctx, "admin-onboarding", map[string]any{"isOnboarded": false})
	if e != nil {
		return nil, e
	}
	return map[string]any{"loginPageMessage": configValue(c, "server", "loginPageMessage"), "trashDays": configValue(c, "trash", "days"), "userDeleteDelay": configValue(c, "user", "deleteDelay"), "oauthButtonText": configValue(c, "oauth", "buttonText"), "oauthAccountManagementUrl": configValue(c, "oauth", "accountManagementUrl"), "isInitialized": !s.environment.SetupAllowed || has, "isOnboarded": onboarding["isOnboarded"], "externalDomain": configValue(c, "server", "externalDomain"), "publicUsers": configValue(c, "server", "publicUsers"), "mapDarkStyleUrl": configValue(c, "map", "darkStyle"), "mapLightStyleUrl": configValue(c, "map", "lightStyle"), "maintenanceMode": false, "minFaces": configValue(c, "machineLearning", "facialRecognition", "minFaces")}, nil
}

// Metadata 在 ctx 下读取 key 并叠加到 fallback；调用方只能传入代码内固定的公开元数据键，返回新对象。
func (s *ServerInfo) Metadata(ctx context.Context, key string, fallback map[string]any) (map[string]any, error) {
	raw, e := s.store.ServerMetadata(ctx, key)
	if e != nil {
		return nil, e
	}
	if len(raw) > 0 {
		var value map[string]any
		if e = json.Unmarshal(raw, &value); e != nil {
			return nil, e
		}
		for k, v := range value {
			fallback[k] = v
		}
	}
	return fallback, nil
}

// Versions 返回 ctx 下的原 worker 历史，不创建或改写版本。
func (s *ServerInfo) Versions(ctx context.Context) ([]domain.VersionRecord, error) {
	return s.store.ServerVersions(ctx)
}

// MediaTypes 返回静态源 MIME 扩展列表，调用方仅用于 JSON 编码，不修改共享切片。
func (s *ServerInfo) MediaTypes() map[string][]string { return s.data.Media }

// About 在ctx下查询激活状态、环境构建元数据和已核验的本地工具版本；Node版本仍为空，不伪造TS运行时。
func (s *ServerInfo) About(ctx context.Context) (map[string]any, error) {
	license, e := s.store.ServerMetadata(ctx, "license")
	if e != nil {
		return nil, e
	}
	result := map[string]any{"version": "v3.4.2", "versionUrl": "https://github.com/immich-app/immich/releases/tag/v3.4.2", "licensed": domain.JSONTruthy(license), "nodejs": "", "ffmpeg": "", "libvips": "", "exiftool": "", "imagemagick": ""}
	for key, value := range s.environment.BuildMetadata {
		result[key] = value
	}
	if s.environment.Versions != nil {
		versions := s.environment.Versions.ReadServerVersions(ctx)
		result["ffmpeg"], result["libvips"], result["exiftool"], result["imagemagick"] = versions.FFmpeg, versions.Libvips, versions.ExifTool, versions.ImageMagick
	}
	return result, nil
}

// Statistics 汇总 ctx 下原统计查询，空用户列表仍编码为 []。
func (s *ServerInfo) Statistics(ctx context.Context) (domain.ServerUsage, error) {
	users, e := s.store.ServerUsersUsage(ctx)
	result := domain.ServerUsage{Users: users}
	for _, u := range users {
		result.Photos += u.Photos
		result.Videos += u.Videos
		result.Usage += u.Usage
		result.UsagePhotos += u.UsagePhotos
		result.UsageVideos += u.UsageVideos
	}
	return result, e
}

// humanSize 把字节数 value 按原 1024 单位与一位精度格式化，B 单位不保留小数。
func humanSize(value uint64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	amount := float64(value)
	i := 0
	for amount >= 1024 && i < len(units)-1 {
		amount /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", amount)
	}
	return fmt.Sprintf("%.1f %s", amount, units[i])
}

// Storage 读取 ctx 下 library 真实磁盘占用；保留 free 与 available 不同的计算语义。
func (s *ServerInfo) Storage(ctx context.Context) (map[string]any, error) {
	d, e := s.disk.ServerDiskUsage(ctx)
	if e != nil {
		return nil, e
	}
	used := d.Total - d.Free
	percentage := math.Round(float64(used)/float64(d.Total)*10000) / 100
	return map[string]any{"diskAvailable": humanSize(d.Available), "diskSize": humanSize(d.Total), "diskUse": humanSize(used), "diskAvailableRaw": d.Available, "diskSizeRaw": d.Total, "diskUseRaw": used, "diskUsagePercentage": percentage}, nil
}
