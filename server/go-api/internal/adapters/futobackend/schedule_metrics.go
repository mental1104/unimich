package futobackend

import (
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/url"
)

// BackupSkipped 向 configuration 指定的真实云异步发送原 skipped/0 指标，id 为远端仓库 ID。
// 与原 backend 方法一样不等 opt-in、不阻塞计划完成；生命周期跟随 Client，错误不影响已跳过任务。
func (c *Client) BackupSkipped(configuration domain.FutoBackendConfiguration, id string) {
	c.mutex.Lock()
	if c.closed {
		c.mutex.Unlock()
		return
	}
	c.waiting.Add(1)
	c.mutex.Unlock()
	go func() {
		defer c.waiting.Done()
		response, e := c.request(c.ctx, configuration, "POST", "/api/metrics/submit/"+url.PathEscape(id)+"/backup/end", []byte(`{"durationMs":0,"status":"skipped"}`))
		if e != nil {
			return
		}
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, response.Body)
	}()
}
