package futobackend

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// supportCredentials 保存提供方签发的短期上传凭据；不序列化到任务、日志或 HTTP 响应。
type supportCredentials struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// OpenFutoSupport 在 ctx 下创建固定云后端的真实支持会话；上传生命周期绑定 Client 而非短期建立上下文。
func (c *Client) OpenFutoSupport(ctx context.Context, job domain.FutoJobStatus, settings domain.FutoSupportSettings) (ports.FutoSupportStream, error) {
	rows, e := c.store.FutoBackends(ctx)
	if e != nil {
		return nil, e
	}
	var config domain.FutoBackendConfiguration
	found := false
	for _, row := range rows {
		if row.ID == "d0368cdd-39ae-40e1-91d6-d81815c65c7e" {
			if e = json.Unmarshal(row.Configuration, &config); e != nil {
				return nil, e
			}
			found = config.Type == "yucca"
			break
		}
	}
	if !found {
		return nil, errors.New("backup cloud account is not connected")
	}
	raw, e := c.repositoryRequest(ctx, config, "POST", "/api/support-logs/sessions", map[string]any{"jobId": job.ID, "jobName": job.Name, "includesPaths": settings.IncludePaths, "clientVersion": "1.18.1"})
	if e != nil {
		return nil, e
	}
	var response struct {
		ID        string    `json:"id"`
		URL       string    `json:"url"`
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if e = json.Unmarshal(raw, &response); e != nil {
		return nil, e
	}
	target, e := url.Parse(response.URL)
	if e != nil {
		return nil, e
	}
	if e = checkFetchURL(target); e != nil {
		return nil, e
	}
	if response.ID == "" || response.Token == "" {
		return nil, errors.New("backup support session is invalid")
	}
	run, cancel := context.WithCancel(c.ctx)
	s := &supportShipper{client: c, config: config, id: response.ID, endpoint: target.String(), credentials: supportCredentials{response.Token, response.ExpiresAt}, includePaths: settings.IncludePaths, ctx: run, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
	s.redactor.key = make([]byte, 32)
	if _, e = rand.Read(s.redactor.key); e != nil {
		cancel()
		return nil, e
	}
	go s.loop()
	return s, nil
}

// supportBatch 对应一个原 4MiB 分道 gzip 批次；seq 仅在发送时分配，不能依赖完成顺序。
type supportBatch struct {
	data  []byte
	lines int64
}

// supportShipper 拥有单个会话的 64MiB/8MiB 预留、最多四并发与有限收尾；不阻塞子进程读取。
type supportShipper struct {
	client                  *Client
	config                  domain.FutoBackendConfiguration
	id, endpoint            string
	includePaths            bool
	redactor                supportRedactor
	ctx                     context.Context
	cancel                  context.CancelFunc
	mutex                   sync.Mutex
	credentialMutex         sync.Mutex
	credentials             supportCredentials
	current                 [2]supportBatch
	sealed                  [2][]supportBatch
	buffered                int
	dropped, sinceDrop, seq int64
	finishing, stopped      bool
	wake                    chan struct{}
	done                    chan struct{}
}

// Push 保存实际 line 的云副本，unchanged 使用可丢弃分道；缓冲达到上限时只计丢弃，不影响业务输出。
func (s *supportShipper) Push(line domain.FutoSupportLine, expendable bool) {
	if !s.includePaths {
		line.Message = s.redactor.line(line.Message)
	}
	raw, _ := domain.FutoJSON(line)
	raw = append(raw, '\n')
	lane := 0
	limit := 72 * 1024 * 1024
	if expendable {
		lane = 1
		limit = 64 * 1024 * 1024
	}
	s.mutex.Lock()
	if s.stopped || s.buffered+len(raw) > limit {
		s.dropped++
		s.sinceDrop++
		s.mutex.Unlock()
		return
	}
	s.current[lane].data = append(s.current[lane].data, raw...)
	s.current[lane].lines++
	s.buffered += len(raw)
	full := len(s.current[lane].data) >= 4*1024*1024
	if full {
		s.sealLocked()
	}
	s.mutex.Unlock()
	if full {
		s.signal()
	}
}

// signal 合并唤醒通知，不为每条工具日志启动协程。
func (s *supportShipper) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// sealLocked 在持有 mutex 时分别封存两条分道，原空分道不创建批次。
func (s *supportShipper) sealLocked() {
	for i := range s.current {
		if s.current[i].lines > 0 {
			s.sealed[i] = append(s.sealed[i], s.current[i])
			s.current[i] = supportBatch{}
		}
	}
}

// nextLocked 在持有 mutex 时优先取 essential，finishing 时为最后一次带 final 的发送保留一个批次。
func (s *supportShipper) nextLocked(holdFinal bool) (supportBatch, int64, int64, bool) {
	n := len(s.sealed[0]) + len(s.sealed[1])
	if n == 0 || holdFinal && n <= 1 {
		return supportBatch{}, 0, 0, false
	}
	lane := 0
	if len(s.sealed[0]) == 0 {
		lane = 1
	}
	b := s.sealed[lane][0]
	s.sealed[lane] = s.sealed[lane][1:]
	s.buffered -= len(b.data)
	seq, dropped := s.seq, s.sinceDrop
	s.seq++
	s.sinceDrop = 0
	return b, seq, dropped, true
}

// loop 是批次唯一调度者，最多四个发送协程；Finish/Client 取消后有界结束并核对未送达行。
func (s *supportShipper) loop() {
	defer close(s.done)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	completed := make(chan bool, 4)
	inflight := 0
	for {
		s.mutex.Lock()
		finish, stop := s.finishing, s.stopped
		for !stop && inflight < 4 {
			b, seq, dropped, ok := s.nextLocked(finish)
			if !ok {
				break
			}
			inflight++
			go func() { completed <- s.send(b, seq, dropped, false) }()
		}
		s.mutex.Unlock()
		if finish && inflight == 0 && !stop {
			s.mutex.Lock()
			b, seq, dropped, ok := s.nextLocked(false)
			if !ok {
				b = supportBatch{}
				seq = s.seq
				s.seq++
				dropped = s.sinceDrop
				s.sinceDrop = 0
			}
			s.mutex.Unlock()
			delivered := s.send(b, seq, dropped, true)
			if !delivered && s.ctx.Err() == nil {
				s.mutex.Lock()
				seq = s.seq
				s.seq++
				dropped = s.sinceDrop
				s.sinceDrop = 0
				s.mutex.Unlock()
				_ = s.send(supportBatch{}, seq, dropped, true)
			}
			s.stopAndDrop()
			return
		}
		if stop && inflight == 0 {
			s.stopAndDrop()
			return
		}
		select {
		case <-ticker.C:
			s.mutex.Lock()
			s.sealLocked()
			s.mutex.Unlock()
		case <-s.wake:
		case <-completed:
			inflight--
		case <-s.ctx.Done():
			s.mutex.Lock()
			s.stopped = true
			s.mutex.Unlock()
			if inflight == 0 {
				s.stopAndDrop()
				return
			}
			<-completed
			inflight--
		}
	}
}

// stopAndDrop 将未开始发送的全部行计入丢弃；已开始的批次由 send 自行结算，避免重复计数。
func (s *supportShipper) stopAndDrop() {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.stopped = true
	for i := range s.current {
		s.dropped += s.current[i].lines
		for _, b := range s.sealed[i] {
			s.dropped += b.lines
		}
		s.current[i] = supportBatch{}
		s.sealed[i] = nil
	}
	s.buffered = 0
}

// token 在 ctx 下串行刷新十分钟内将到期的凭据，401 置过期后下一次尝试重新签发；秘密不进入错误。
func (s *supportShipper) token(ctx context.Context) (string, error) {
	s.credentialMutex.Lock()
	defer s.credentialMutex.Unlock()
	if time.Until(s.credentials.ExpiresAt) > 10*time.Minute {
		return s.credentials.Token, nil
	}
	raw, e := s.client.repositoryRequest(ctx, s.config, "POST", "/api/support-logs/sessions/"+url.PathEscape(s.id)+"/token", nil)
	if e != nil {
		return "", e
	}
	var credentials supportCredentials
	if e = json.Unmarshal(raw, &credentials); e != nil {
		return "", e
	}
	if credentials.Token == "" {
		return "", errors.New("backup support token is invalid")
	}
	s.credentials = credentials
	return credentials.Token, nil
}

// post 发送一个 gzip NDJSON 批次，60 秒请求限时；4xx 除 401 为永久拒绝，其他错误可有限重试。
func (s *supportShipper) post(body []byte, seq, dropped int64, final bool) (bool, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 60*time.Second)
	defer cancel()
	token, e := s.token(ctx)
	if e != nil {
		s.mutex.Lock()
		s.stopped = true
		s.mutex.Unlock()
		return true, e
	}
	request, e := http.NewRequestWithContext(ctx, "POST", s.endpoint, bytes.NewReader(body))
	if e != nil {
		return true, e
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/x-ndjson")
	request.Header.Set("Content-Encoding", "gzip")
	request.Header.Set("X-Batch-Seq", strconv.FormatInt(seq, 10))
	request.Header.Set("X-Dropped-Lines", strconv.FormatInt(dropped, 10))
	if final {
		request.Header.Set("X-Batch-Final", "true")
	}
	response, e := s.client.http.Do(request)
	if e != nil {
		return false, e
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return false, nil
	}
	if response.StatusCode == 401 {
		s.credentialMutex.Lock()
		if s.credentials.Token == token {
			s.credentials.ExpiresAt = time.Time{}
		}
		s.credentialMutex.Unlock()
		return false, errors.New("backup support token rejected")
	}
	return response.StatusCode >= 400 && response.StatusCode < 500, errors.New("backup support batch rejected")
}

// send 对固定 seq 的实际压缩批次最多尝试八次，指数退避上限三十秒；失败按行数结算并保留丢弃通知。
func (s *supportShipper) send(batch supportBatch, seq, dropped int64, final bool) bool {
	var buffer bytes.Buffer
	zip := gzip.NewWriter(&buffer)
	_, _ = zip.Write(batch.data)
	_ = zip.Close()
	delivered := false
	for attempt := 0; attempt < 8; attempt++ {
		permanent, e := s.post(buffer.Bytes(), seq, dropped, final)
		if e == nil {
			delivered = true
			break
		}
		if permanent || s.ctx.Err() != nil || attempt == 7 {
			break
		}
		delay := time.Second * time.Duration(1<<attempt)
		if delay > 30*time.Second {
			delay = 30 * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-s.ctx.Done():
			timer.Stop()
		}
	}
	if !delivered {
		s.mutex.Lock()
		s.dropped += batch.lines
		s.sinceDrop += batch.lines + dropped
		s.mutex.Unlock()
	}
	return delivered
}

// Finish 封存最后日志并等待最多三十秒，超时取消上传再给一秒宽限；只由拥有该会话的任务调用一次。
func (s *supportShipper) Finish() (string, int64) {
	s.mutex.Lock()
	s.finishing = true
	s.sealLocked()
	s.mutex.Unlock()
	s.signal()
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	select {
	case <-s.done:
	case <-timer.C:
		s.cancel()
		select {
		case <-s.done:
		case <-time.After(time.Second):
		}
	}
	s.cancel()
	s.mutex.Lock()
	dropped := s.dropped
	s.mutex.Unlock()
	return s.id, dropped
}
