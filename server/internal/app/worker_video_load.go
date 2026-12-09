package app

import (
	"context"
	"log/slog"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
)

// workerVideoLoad 保存原相邻CPU/磁盘样本及本地暂停状态，仅由单个观察循环访问。
type workerVideoLoad struct {
	paused bool
	cpu    *workerCPUSample
	disk   *workerDiskSample
}

// workerCPUSample 对应原/proc/stat前8列，guest已包含于user/nice，不重复累加。
type workerCPUSample struct{ idle, total, wait float64 }

// workerDiskSample 保存原每个真实设备的io毫秒及采样时钟，新设备不参与首个差分。
type workerDiskSample struct {
	at      int64
	devices map[string]float64
}

var workerPressureAverage = regexp.MustCompile(`avg10=([\d.]+)`)
var workerIgnoredDevice = regexp.MustCompile(`^(loop|ram|zram|fd|sr)`)

// workerLoadNumber 保留原Number在非法计数上的NaN语义，不把坏样本伪造为0负载。
func workerLoadNumber(raw string) float64 {
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return math.NaN()
	}
	return value
}

// workerPressure 提取首个some行的avg10；文件/字段缺失返回nil，不要求内核开启PSI。
func workerPressure(path string) *float64 {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "some ") {
			continue
		}
		m := workerPressureAverage.FindStringSubmatch(line)
		if len(m) < 2 {
			return nil
		}
		value := workerLoadNumber(m[1])
		return &value
	}
	return nil
}

// cpuUsage 更新原CPU样本，首轮/时钟未前进保守按100%，返回忙碌与iowait百分比。
func (s *workerVideoLoad) cpuUsage(raw []byte) (float64, float64) {
	line := strings.SplitN(string(raw), "\n", 2)[0]
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return 100, 100
	}
	values := []float64{}
	for _, field := range fields[1:] {
		values = append(values, workerLoadNumber(field))
	}
	sample := workerCPUSample{idle: values[3]}
	if len(values) > 4 {
		sample.wait = values[4]
		sample.idle += values[4]
	}
	for i := 0; i < len(values) && i < 8; i++ {
		sample.total += values[i]
	}
	previous := s.cpu
	s.cpu = &sample
	if previous == nil || sample.total <= previous.total {
		return 100, 100
	}
	delta := sample.total - previous.total
	return math.Max(0, math.Min(100, 100*(1-(sample.idle-previous.idle)/delta))), math.Max(0, math.Min(100, 100*(sample.wait-previous.wait)/delta))
}

// diskUsage 更新原设备样本，首轮100%，没有可比较设备时返回nil；排除loop/ram等虚拟设备。
func (s *workerVideoLoad) diskUsage(raw []byte, now int64) *float64 {
	sample := &workerDiskSample{at: now, devices: map[string]float64{}}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 13 || workerIgnoredDevice.MatchString(fields[2]) {
			continue
		}
		sample.devices[fields[2]] = workerLoadNumber(fields[12])
	}
	previous := s.disk
	s.disk = sample
	if previous == nil || now <= previous.at {
		value := float64(100)
		return &value
	}
	var result *float64
	for name, current := range sample.devices {
		before, exists := previous.devices[name]
		if !exists {
			continue
		}
		value := math.Max(0, 100*(current-before)/float64(now-previous.at))
		if result == nil {
			result = &value
		} else {
			*result = math.Max(*result, value)
		}
	}
	if result != nil {
		*result = math.Min(100, *result)
	}
	return result
}

// workerLoadAtLeast 对应原可空指标判断，nil和NaN都不单独触发阈值。
func workerLoadAtLeast(value *float64, limit float64) bool { return value != nil && *value >= limit }

// shouldPause 保留照片优先及原暂停/恢复滞回阈值，不将两组阈值合成单一门槛。
func (s *workerVideoLoad) shouldPause(cpu, io, disk *float64, busy, wait float64, photos bool) bool {
	if photos {
		return true
	}
	if s.paused {
		return workerLoadAtLeast(cpu, 5) || workerLoadAtLeast(io, 2) || workerLoadAtLeast(disk, 60) || busy >= 50 || wait >= 5
	}
	return workerLoadAtLeast(cpu, 10) || workerLoadAtLeast(io, 5) || workerLoadAtLeast(disk, 80) || busy >= 65 || wait >= 10
}

// update 在ctx下更新一次原负载门；指标/Redis不可读沿原规则恢复，避免永久搁置视频元数据。
// 只改变当前消费者本地暂停，不触碰管理员全局暂停；日志只在实际状态变化时输出。
func (s *workerVideoLoad) update(ctx context.Context, worker *jobqueue.Consumer, queues *jobqueue.WorkerLoadQueues) {
	stat, err := os.ReadFile("/proc/stat")
	pause := false
	if err == nil {
		busy, wait := s.cpuUsage(stat)
		var disk *float64
		if raw, readErr := os.ReadFile("/proc/diskstats"); readErr == nil {
			disk = s.diskUsage(raw, time.Now().UnixMilli())
		}
		var photos bool
		photos, err = queues.PhotoPending(ctx)
		if err == nil {
			pause = s.shouldPause(workerPressure("/proc/pressure/cpu"), workerPressure("/proc/pressure/io"), disk, busy, wait, photos)
		}
	}
	if ctx.Err() != nil {
		return
	}
	if pause == s.paused {
		return
	}
	s.paused = pause
	if pause {
		if err := worker.PauseLocal(ctx); err != nil {
			slog.Warn("Video metadata local pause failed", "error", err)
		}
	} else {
		_ = worker.ResumeLocal(ctx)
	}
	if err != nil {
		slog.Warn("Unable to read host load metrics; allowing video metadata extraction", "error", err)
	} else {
		slog.Info("Video metadata load gate changed", "paused", pause)
	}
}

// RunVideoGate 在ctx寿命内立即采样并每5秒观察一次，退出后不再恢复或暂停消费者。
// 队列句柄由外层拥有，须等待本方法返回再关闭；同一角色只运行一份，不重叠产生采样任务。
func (w *standardConsumers) RunVideoGate(ctx context.Context, queues *jobqueue.WorkerLoadQueues) error {
	worker := w.consumers["videoMetadataExtraction"]
	if worker == nil {
		return nil
	}
	state := &workerVideoLoad{paused: true}
	state.update(ctx, worker, queues)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			state.update(ctx, worker, queues)
		}
	}
}
