package config

import (
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"net"
	"os"
	"strconv"
	"strings"
	"unicode"
)

// Worker 描述分阶段原生 worker 的明确接管范围；未实现职责不会静默降级为可运行。
type Worker struct {
	Full                                         bool
	Queues                                       []string
	UnicodeBinary, HealthAddress, MetricsAddress string
	JobMetrics                                   bool
}

// workerSet 沿原 asSet 语义移除空白并去重，空输入使用调用方显式默认集合。
func workerSet(raw string) map[string]bool {
	raw = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '\ufeff' {
			return -1
		}
		return r
	}, raw)
	result := map[string]bool{}
	for _, value := range strings.Split(raw, ",") {
		if value != "" {
			result[value] = true
		}
	}
	return result
}

// WorkerHealthAddress 只解析内部探针端口；探针不得为验证健康而连接数据库或创建消费者。
func WorkerHealthAddress() (string, error) {
	port, err := strconv.ParseUint(value("UNIMICH_WORKER_HEALTH_PORT", "2284"), 10, 16)
	if err != nil || port == 0 {
		return "", errors.New("invalid worker health port")
	}
	return net.JoinHostPort("127.0.0.1", strconv.FormatUint(port, 10)), nil
}

// LoadWorker 读取独立 worker 角色；当前仅允许显式 nikonPairing，拒绝默认全队列和未迁移 telemetry。
// 新进程不提供 API；配置解析不触发 I/O，不输出环境中的连接凭据。
func LoadWorker() (Worker, error) {
	queues := workerSet(os.Getenv("UNIMICH_WORKER_QUEUES"))
	full := len(queues) == 0 || (len(queues) == 1 && queues["all"])
	if !full && (len(queues) != 1 || !queues["nikonPairing"]) {
		return Worker{}, errors.New("worker queue set must be all or nikonPairing")
	}
	included := workerSet(os.Getenv("IMMICH_WORKERS_INCLUDE"))
	excluded := workerSet(os.Getenv("IMMICH_WORKERS_EXCLUDE"))
	if len(included) == 0 {
		included["microservices"] = true
	}
	for name := range excluded {
		delete(included, name)
	}
	if len(included) != 1 || !included["microservices"] {
		return Worker{}, errors.New("microservices-only worker role required")
	}
	if os.Getenv("DB_URL") != "" {
		return Worker{}, errors.New("DB_URL is not supported by the staged Go worker")
	}
	metrics := workerSet(os.Getenv("IMMICH_TELEMETRY_INCLUDE"))
	if os.Getenv("IMMICH_TELEMETRY_INCLUDE") == "all" {
		metrics = map[string]bool{"api": true, "host": true, "io": true, "repo": true, "job": true}
	}
	for name := range workerSet(os.Getenv("IMMICH_TELEMETRY_EXCLUDE")) {
		delete(metrics, name)
	}
	for name := range metrics {
		if name != "job" {
			return Worker{}, errors.New("selected telemetry group is not migrated to the staged Go worker")
		}
	}
	health, err := WorkerHealthAddress()
	if err != nil {
		return Worker{}, err
	}
	config := Worker{Queues: []string{"nikonPairing"}, UnicodeBinary: value("UNIMICH_SEARCH_UNICODE_BINARY", "/usr/local/bin/unimich-search-unicode"), HealthAddress: health, JobMetrics: metrics["job"]}
	config.Full = full
	if full {
		config.Queues = domain.QueueNames()
	}
	if config.JobMetrics {
		port, err := strconv.ParseUint(value("IMMICH_MICROSERVICES_METRICS_PORT", "8082"), 10, 16)
		if err != nil || port == 0 {
			return Worker{}, errors.New("invalid worker metrics port")
		}
		config.MetricsAddress = net.JoinHostPort(value("IMMICH_HOST", "::"), strconv.FormatUint(port, 10))
	}
	return config, nil
}
