package application

import (
	"context"
	"time"
)

// RunWorkerTimelineDiscovery 沿原启动立即扫描和每5秒合并发现；停止时禁止新发现并等待已开始SQL完成，不恢复暂停。
// s必须由本worker代独占持有，Close在消费者结束后由装配层调用；parent不应随正常信号提前取消已开始的发现。
func (s *TimelineDates) RunWorkerTimelineDiscovery(ctx context.Context) error {
	if !s.queue.Enabled() {
		return nil
	}
	timer := time.NewTicker(5 * time.Second)
	defer timer.Stop()
	s.requestReconciliation()
	for {
		select {
		case <-ctx.Done():
			s.mutex.Lock()
			s.stopping = true
			s.mutex.Unlock()
			s.work.Wait()
			return nil
		case <-timer.C:
			s.requestReconciliation()
		}
	}
}

// RequestWorkerTimelineDiscovery 复用原合并发现门，供自定义队列启动及元数据事件使用，不直接执行文件业务。
func (s *TimelineDates) RequestWorkerTimelineDiscovery() { s.requestReconciliation() }
