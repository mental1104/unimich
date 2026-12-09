package observability

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

var workerMetricAcronym = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`)
var workerMetricWord = regexp.MustCompile(`([a-z0-9])([A-Z])`)
var workerMetricOther = regexp.MustCompile(`[^a-zA-Z0-9_]+`)

// WorkerMetrics 实现原 jobs 组的计数/活动量；锁只保护内存快照，不持有数据库连接。
// enabled=false 对应原 MetricGroupRepository 禁用状态，不创建额外 HTTP 服务或指标。
type WorkerMetrics struct {
	enabled          bool
	mutex            sync.Mutex
	counters, gauges map[string]int64
}

// NewWorkerMetrics 创建当前进程的 jobs 组；指标重置与进程生命周期一致。
func NewWorkerMetrics(enabled bool) *WorkerMetrics {
	return &WorkerMetrics{enabled: enabled, counters: map[string]int64{}, gauges: map[string]int64{}}
}

// workerMetricName 按标准任务 ASCII 名的原 snakeCase 边界转换指标键，不把任务 ID/负载做标签。
func workerMetricName(value string) string {
	return strings.ToLower(strings.Trim(workerMetricOther.ReplaceAllString(workerMetricWord.ReplaceAllString(workerMetricAcronym.ReplaceAllString(value, "${1}_${2}"), "${1}_${2}"), "_"), "_"))
}

// JobStarted 对应原队列 active up/down counter 的 +1，不因 ctx 取消而丢失进程内记账。
func (m *WorkerMetrics) JobStarted(_ context.Context, job ports.QueuedJob) error {
	if m.enabled {
		m.mutex.Lock()
		m.gauges["immich_queues_"+workerMetricName(job.Queue)+"_active"]++
		m.mutex.Unlock()
	}
	return nil
}

// JobCompleted 对应原 finally 中的 active -1，包括处理器失败和监听器错误。
func (m *WorkerMetrics) JobCompleted(_ context.Context, job ports.QueuedJob) error {
	if m.enabled {
		m.mutex.Lock()
		m.gauges["immich_queues_"+workerMetricName(job.Queue)+"_active"]--
		m.mutex.Unlock()
	}
	return nil
}

// JobSucceeded 只对原三个显式状态累加计数；undefined 或其他结果不创建成功指标。
func (m *WorkerMetrics) JobSucceeded(_ context.Context, job ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	if outcome == domain.WorkerJobSuccess || outcome == domain.WorkerJobSkipped || outcome == domain.WorkerJobFailed {
		m.addJob(job, string(outcome))
	}
	return nil
}

// JobErrored 对应原 JobError 的 failed 计数，原错误文本不进入指标或标签。
func (m *WorkerMetrics) JobErrored(_ context.Context, job ports.QueuedJob, _ error) error {
	m.addJob(job, "failed")
	return nil
}

// addJob 修改固定任务名/状态的计数，禁用组不累加。
func (m *WorkerMetrics) addJob(job ports.QueuedJob, status string) {
	if !m.enabled {
		return
	}
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.counters["immich_jobs_"+workerMetricName(job.Name)+"_"+status+"_total"]++
}

// ServeHTTP 输出原 Prometheus jobs 指标名和值；无连接、凭据或资产信息，非 GET 请求拒绝。
func (m *WorkerMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	m.mutex.Lock()
	counters, gauges := map[string]int64{}, map[string]int64{}
	for key, value := range m.counters {
		counters[key] = value
	}
	for key, value := range m.gauges {
		gauges[key] = value
	}
	m.mutex.Unlock()
	names := []string{}
	for name := range counters {
		names = append(names, name)
	}
	for name := range gauges {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		kind, value := "counter", counters[name]
		if gauge, ok := gauges[name]; ok {
			kind = "gauge"
			value = gauge
		}
		// 保留原导出器的固定作用域标签，避免现有 Grafana 查询和告警丢失时间序列。
		_, _ = fmt.Fprintf(w, "# TYPE %s %s\n%s{otel_scope_name=\"nestjs-otel\"} %d\n", name, kind, name, value)
	}
}
