package config

import "testing"

// TestStagedWorkerScope 验证未指定/未实现范围拒绝启动，已迁移 RAW/job 指标配置保留明确含义。
func TestStagedWorkerScope(t *testing.T) {
	for _, key := range []string{"UNIMICH_WORKER_QUEUES", "IMMICH_WORKERS_INCLUDE", "IMMICH_WORKERS_EXCLUDE", "IMMICH_TELEMETRY_INCLUDE", "IMMICH_TELEMETRY_EXCLUDE", "DB_URL", "UNIMICH_WORKER_HEALTH_PORT", "IMMICH_MICROSERVICES_METRICS_PORT"} {
		t.Setenv(key, "")
	}
	if options, err := LoadWorker(); err != nil || !options.Full || len(options.Queues) < 18 {
		t.Fatalf("Full worker scope rejected: %+v %v", options, err)
	}
	t.Setenv("UNIMICH_WORKER_HEALTH_PORT", "2284")
	t.Setenv("IMMICH_MICROSERVICES_METRICS_PORT", "8082")
	t.Setenv("UNIMICH_WORKER_QUEUES", "nikonPairing,metadataExtraction")
	if _, err := LoadWorker(); err == nil {
		t.Fatal("Unmigrated queue accepted")
	}
	t.Setenv("UNIMICH_WORKER_QUEUES", "nikonPairing")
	t.Setenv("IMMICH_TELEMETRY_INCLUDE", "job")
	options, err := LoadWorker()
	if err != nil || !options.JobMetrics || options.HealthAddress != "127.0.0.1:2284" {
		t.Fatalf("RAW worker configuration rejected: %+v %v", options, err)
	}
	t.Setenv("IMMICH_TELEMETRY_INCLUDE", "all")
	if _, err := LoadWorker(); err == nil {
		t.Fatal("Unmigrated telemetry silently ignored")
	}
	t.Setenv("IMMICH_TELEMETRY_EXCLUDE", "api,host,io,repo")
	if _, err := LoadWorker(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IMMICH_WORKERS_INCLUDE", "api,microservices")
	if _, err := LoadWorker(); err == nil {
		t.Fatal("API role was accepted by standalone worker")
	}
	t.Setenv("IMMICH_WORKERS_EXCLUDE", "api")
	if _, err := LoadWorker(); err != nil {
		t.Fatal(err)
	}
}
