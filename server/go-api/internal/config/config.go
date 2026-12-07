package config

import (
	"errors"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
)

// Config 是进程启动需要的显式配置，DBPassword 只传给数据库连接，不允许序列化或记录日志。
type Config struct {
	OAuthExtraCA                                string
	BuildData                                   string
	Environment                                 string
	IphoneBackup                                IphoneBackup
	PipelineAutoResume                          bool
	PipelinePauseMs, PipelineCheckMs            int64
	ExternalContentHashIndex                    bool
	HLSTempDir                                  string
	LogLevel                                    string
	ConfigFile                                  string
	MachineLearningEnabled, SetupAllowed        bool
	MachineLearningURL                          string
	BuildMetadata                               map[string]string
	ExperimentalHLS                             bool
	MediaLocation                               string
	Address, DBHost, DBUser, DBPassword, DBName string
	DBPort                                      uint16
	RedisAddress, RedisUsername, RedisPassword  string
	RedisDB                                     int
}

// value 读取环境 name，未配置时使用 fallback；只对非秘密默认值使用此辅助函数。
func value(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// Load 读取当前进程环境，校验监听及数据库端口，返回配置或不含凭据的错误。
func Load() (Config, error) {
	pauseMs, err := pauseMilliseconds("IMMICH_FORK_PIPELINE_PAUSE_MS", 900000, 1000, 86400000)
	if err != nil {
		return Config{}, err
	}
	checkMs, err := pauseMilliseconds("IMMICH_FORK_PIPELINE_CHECK_MS", 10000, 250, 60000)
	if err != nil {
		return Config{}, err
	}
	port, err := strconv.ParseUint(value("DB_PORT", "5432"), 10, 16)
	if err != nil || port == 0 {
		return Config{}, errors.New("invalid database port")
	}
	httpPort := value("IMMICH_PORT", "2283")
	if p, e := strconv.ParseUint(httpPort, 10, 16); e != nil || p == 0 {
		return Config{}, errors.New("invalid HTTP port")
	}
	password := os.Getenv("DB_PASSWORD")
	if password == "" {
		return Config{}, errors.New("database password is required")
	}
	redisPort, e := strconv.ParseUint(value("REDIS_PORT", "6379"), 10, 16)
	if e != nil || redisPort == 0 {
		return Config{}, errors.New("invalid Redis port")
	}
	redisDB, e := strconv.Atoi(value("REDIS_DBINDEX", "0"))
	if e != nil || redisDB < 0 {
		return Config{}, errors.New("invalid Redis database")
	}
	buildMetadata := map[string]string{}
	for key, name := range map[string]string{"build": "IMMICH_BUILD", "buildUrl": "IMMICH_BUILD_URL", "buildImage": "IMMICH_BUILD_IMAGE", "buildImageUrl": "IMMICH_BUILD_IMAGE_URL", "repository": "IMMICH_REPOSITORY", "repositoryUrl": "IMMICH_REPOSITORY_URL", "sourceRef": "IMMICH_SOURCE_REF", "sourceCommit": "IMMICH_SOURCE_COMMIT", "sourceUrl": "IMMICH_SOURCE_URL", "thirdPartySourceUrl": "IMMICH_THIRD_PARTY_SOURCE_URL", "thirdPartyBugFeatureUrl": "IMMICH_THIRD_PARTY_BUG_FEATURE_URL", "thirdPartyDocumentationUrl": "IMMICH_THIRD_PARTY_DOCUMENTATION_URL", "thirdPartySupportUrl": "IMMICH_THIRD_PARTY_SUPPORT_URL"} {
		if v, ok := os.LookupEnv(name); ok {
			buildMetadata[key] = v
		}
	}
	return Config{ExperimentalHLS: os.Getenv("IMMICH_EXPERIMENTAL_IOS_HLS") == "true", OAuthExtraCA: os.Getenv("NODE_EXTRA_CA_CERTS"), BuildData: value("IMMICH_BUILD_DATA", "/build"), Environment: value("IMMICH_ENV", "production"), IphoneBackup: loadIphoneBackup(), PipelineAutoResume: os.Getenv("IMMICH_FORK_PIPELINE_AUTO_RESUME") == "true", PipelinePauseMs: pauseMs, PipelineCheckMs: checkMs, ExternalContentHashIndex: os.Getenv("IMMICH_EXTERNAL_CONTENT_HASH_INDEX") == "true", HLSTempDir: os.Getenv("IMMICH_HLS_TEMP_DIR"), LogLevel: os.Getenv("IMMICH_LOG_LEVEL"), ConfigFile: os.Getenv("IMMICH_CONFIG_FILE"), MachineLearningEnabled: os.Getenv("IMMICH_MACHINE_LEARNING_ENABLED") != "false", MachineLearningURL: value("IMMICH_MACHINE_LEARNING_URL", "http://immich-machine-learning:3003"), SetupAllowed: os.Getenv("IMMICH_ALLOW_SETUP") != "false", BuildMetadata: buildMetadata, MediaLocation: value("IMMICH_MEDIA_LOCATION", "/data"), Address: net.JoinHostPort(value("IMMICH_HOST", "0.0.0.0"), httpPort), DBHost: value("DB_HOSTNAME", "database"), DBPort: uint16(port), DBUser: value("DB_USERNAME", "postgres"), DBName: value("DB_DATABASE_NAME", "immich"), DBPassword: password, RedisAddress: net.JoinHostPort(value("REDIS_HOSTNAME", "redis"), strconv.FormatUint(redisPort, 10)), RedisUsername: os.Getenv("REDIS_USERNAME"), RedisPassword: os.Getenv("REDIS_PASSWORD"), RedisDB: redisDB}, nil
}

// pauseMilliseconds 将 name 环境值按原 Number/coerce.int 规则读取为毫秒；缺失使用 fallback，空值不回退。
// minimum/maximum 为原闭区间；拒绝无穷、非整数和越界，返回的错误不包含原环境值。
func pauseMilliseconds(name string, fallback, minimum, maximum int64) (int64, error) {
	raw, exists := os.LookupEnv(name)
	if !exists {
		return fallback, nil
	}
	raw = strings.TrimSpace(raw)
	var number float64
	var err error
	if raw != "" {
		number, err = strconv.ParseFloat(raw, 64)
		if err != nil {
			var integer int64
			integer, err = strconv.ParseInt(raw, 0, 64)
			number = float64(integer)
		}
	}
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number || number < float64(minimum) || number > float64(maximum) {
		return 0, errors.New("invalid pipeline pause configuration")
	}
	return int64(number), nil
}
