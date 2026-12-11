package application

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"path/filepath"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// Enabled 检查可选的首次封存门禁；不查询任何文件存在性，读取失败传播给请求。
func (s *ContentProofs) Enabled(ctx context.Context) (bool, error) {
	if _, ok := s.sources.(ports.ContentMediaPossessionSources); ok {
		photos, err := s.MediaEnabled(ctx, "IMAGE")
		if err != nil {
			return false, err
		}
		videos, err := s.MediaEnabled(ctx, "VIDEO")
		return photos || videos, err
	}
	if ready, ok := s.sources.(ports.ContentUploadReadiness); ok {
		return ready.Ready(ctx)
	}
	return true, nil
}

// MediaEnabled 报告一类媒体是否可免传，旧实现仍沿用其原门禁。
func (s *ContentProofs) MediaEnabled(ctx context.Context, kind string) (bool, error) {
	if sources, ok := s.sources.(ports.ContentMediaPossessionSources); ok {
		return sources.ReadyMedia(ctx, kind)
	}
	return s.Enabled(ctx)
}

// ContentProofMaxBytes 限制可选免传验证的单次读取；更大文件继续使用兼容的原上传 API。
const ContentProofMaxBytes int64 = 64 * 1024 * 1024

// contentProofWindow 让未命中、错误证明、过期和繁忙采用相同等待窗口；超时退回普通上传。
const contentProofWindow = 250 * time.Millisecond

// ContentChallenge 是与来源无关的新鲜随机挑战；签发阶段绝不读取内容目录。
type ContentChallenge struct {
	ID        string `json:"id"`
	Nonce     string `json:"nonce"`
	ExpiresIn int    `json:"expiresIn"`
	Algorithm string `json:"algorithm"`
}

// contentChallengeState 只保存在当前进程内，绑定登录账号、完整摘要、大小及上传文件名。
type contentChallengeState struct {
	actor, filename string
	digest          []byte
	size            int64
	nonce           []byte
	expires         time.Time
	issued          time.Time
	large           bool
}

// ContentProofs 以新鲜 nonce 为 HMAC 密钥、完整文件字节为消息验证持有，不能用已知 SHA-256 代替文件。
// 采用单次、限时挑战和全局/账号容量限制；重启失去挑战时客户端退回普通上传，不丢失资产。
type ContentProofs struct {
	media      *Media
	sources    ports.ContentPossessionSources
	ctx        context.Context
	cancel     context.CancelFunc
	mu         sync.Mutex
	challenges map[string]contentChallengeState
	active     map[string]bool
	jobs       map[string]*contentProofJob
	closing    bool
	wg         sync.WaitGroup
}

// NewContentProofs 借用 media/sources；parent 控制关闭，调用方必须在依赖关闭前调用 Close。
func NewContentProofs(parent context.Context, media *Media, sources ports.ContentPossessionSources) *ContentProofs {
	ctx, cancel := context.WithCancel(parent)
	return &ContentProofs{media: media, sources: sources, ctx: ctx, cancel: cancel, challenges: make(map[string]contentChallengeState), active: make(map[string]bool), jobs: make(map[string]*contentProofJob)}
}

// Close 停止接收验证并等待当前最多两个只读验证任务结束，不创建或删除其他用户资产。
func (s *ContentProofs) Close() {
	s.mu.Lock()
	s.closing = true
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
}

// Issue 仅校验 actor、完整摘要 digest、size 和 filename 后签发随机挑战；命中与未命中响应完全相同。
// filename 是本次客户端显示名；输入校验或容量不足按新协议返回错误，不查询服务器是否有文件。
func (s *ContentProofs) Issue(ctx context.Context, actor domain.Actor, digest string, size int64, filename string, large ...bool) (ContentChallenge, error) {
	if actor.SharedLink != nil {
		return ContentChallenge{}, fault(domain.Unauthenticated, "Login required")
	}
	if err := s.media.CheckUploadAccess(ctx, actor, filename); err != nil {
		return ContentChallenge{}, err
	}
	isLarge := len(large) > 0 && large[0]
	maximum := ContentProofMaxBytes
	ttl := 30 * time.Second
	if isLarge {
		maximum = ContentProofMaxFileBytes
	}
	raw, err := hex.DecodeString(digest)
	if err != nil || len(raw) != 32 || size <= 0 || size > maximum || len(filename) == 0 || len(filename) > 1024 || domain.MediaType(filepath.Ext(filename)) == "" {
		return ContentChallenge{}, fault(domain.Invalid, "Invalid content challenge")
	}
	if isLarge {
		ttl = verificationBudget(size)
		if ttl < 5*time.Minute {
			ttl = 5 * time.Minute
		}
	}
	enabled, err := s.MediaEnabled(ctx, domain.MediaType(filepath.Ext(filename)))
	if err != nil {
		return ContentChallenge{}, err
	}
	if !enabled {
		return ContentChallenge{}, fault(domain.Unavailable, "Media verification is awaiting inventory")
	}
	nonce := make([]byte, 32)
	if _, err = rand.Read(nonce); err != nil {
		return ContentChallenge{}, err
	}
	now := time.Now()
	id := domain.NewFutoUUID()
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	oldestJob := ""
	for key, job := range s.jobs {
		if !job.expires.After(now) {
			delete(s.jobs, key)
		} else if job.reply.Status != "processing" && (oldestJob == "" || job.expires.Before(s.jobs[oldestJob].expires)) {
			oldestJob = key
		}
	}
	oldestChallenge := ""
	for key, value := range s.challenges {
		if !value.expires.After(now) {
			delete(s.challenges, key)
		} else if value.actor == actor.User.ID {
			count++
			if value.large && (oldestChallenge == "" || value.issued.Before(s.challenges[oldestChallenge].issued)) {
				oldestChallenge = key
			}
		}
	}
	// 新协议取消读盘后可能未提交证明；只替换本人的最旧未提交挑战，容量仍不超过八个。
	if isLarge && count >= 8 && oldestChallenge != "" {
		delete(s.challenges, oldestChallenge)
		count--
	}
	// 结果缓存不能阻断第 1025 个文件；回收后的旧请求必须重新预检，不得转为普通上传。
	if len(s.challenges)+len(s.jobs) >= 1024 && oldestJob != "" {
		delete(s.jobs, oldestJob)
	}
	if s.closing || len(s.challenges)+len(s.jobs) >= 1024 || count >= 8 {
		return ContentChallenge{}, fault(domain.Unavailable, "Content verification unavailable")
	}
	s.challenges[id] = contentChallengeState{actor: actor.User.ID, filename: filename, digest: raw, size: size, nonce: nonce, expires: now.Add(ttl), issued: now, large: isLarge}
	return ContentChallenge{ID: id, Nonce: base64.StdEncoding.EncodeToString(nonce), ExpiresIn: int(ttl.Seconds()), Algorithm: "hmac-sha256-file-v1"}, nil
}

// Complete 消耗 actor 的 id 挑战，proof 是 HMAC-SHA256(nonce,完整文件) 的十六进制结果。
// 不成立或无法及时验证均返回 nil（普通上传），只在真实持有文件且同步资产事务完成后返回本人的资产结果。
func (s *ContentProofs) Complete(ctx context.Context, actor domain.Actor, id, proof string, created, modified time.Time, favorite, hidden bool, motionID *string) (*domain.MediaResult, error) {
	deadline := time.Now().Add(contentProofWindow)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	s.mu.Lock()
	state, valid := s.challenges[id]
	valid = valid && !state.large && state.actor == actor.User.ID && state.expires.After(time.Now()) && actor.SharedLink == nil && !s.closing
	if valid {
		delete(s.challenges, id)
	}
	claimed, decodeErr := hex.DecodeString(proof)
	valid = valid && decodeErr == nil && len(claimed) == 32 && !s.active[actor.User.ID] && len(s.active) < 2
	if valid {
		s.active[actor.User.ID] = true
		s.wg.Add(1)
	}
	s.mu.Unlock()
	phase, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	result := make(chan *domain.StagedMedia)
	if valid {
		go func() {
			defer func() {
				// 未命中也占满同一窗口，不能靠并发配额释放速度探测候选是否存在。
				wait := time.NewTimer(time.Until(deadline))
				defer wait.Stop()
				select {
				case <-wait.C:
				case <-s.ctx.Done():
				}
				s.mu.Lock()
				delete(s.active, actor.User.ID)
				s.mu.Unlock()
				s.wg.Done()
			}()
			file := s.verify(phase, actor, state, claimed)
			select {
			case result <- file:
			case <-phase.Done():
				if file != nil {
					_ = s.media.Discard(*file)
				}
			}
		}()
	}
	var staged *domain.StagedMedia
	select {
	case staged = <-result:
		// 结果即使提前完成也等到相同窗口，错误证明不能通过目录命中耗时探测存在性。
		select {
		case <-timer.C:
		case <-ctx.Done():
			if staged != nil {
				_ = s.media.Discard(*staged)
			}
			return nil, ctx.Err()
		}
	case <-timer.C:
		cancel()
		return nil, nil
	case <-ctx.Done():
		cancel()
		return nil, ctx.Err()
	}
	if staged == nil {
		return nil, nil
	}
	retained := false
	defer func() {
		if !retained {
			_ = s.media.Discard(*staged)
		}
	}()
	visibility := "timeline"
	if hidden {
		visibility = "hidden"
	}
	response, keep, err := s.media.Upload(ctx, actor, domain.MediaCreate{File: *staged, CreatedAt: created, ModifiedAt: modified, Favorite: favorite, Visibility: visibility, MotionID: motionID})
	retained = keep
	if err != nil {
		return nil, err
	}
	return &response, nil
}

// verify 在 ctx 截止前将候选完整字节固定到本请求暂存文件；错误、未命中和证明不符不留下文件。
// state 的 nonce 只能用作 HMAC 密钥，消息必须是文件本身；公开整文件摘要不能构成持有证明。
func (s *ContentProofs) verify(ctx context.Context, actor domain.Actor, state contentChallengeState, claimed []byte) *domain.StagedMedia {
	file, _ := s.verifyFile(ctx, actor, state, claimed)
	return file
}

func (s *ContentProofs) verifyFile(ctx context.Context, actor domain.Actor, state contentChallengeState, claimed []byte) (*domain.StagedMedia, error) {
	kind := domain.MediaType(filepath.Ext(state.filename))
	var err error
	var source io.ReadCloser
	if scoped, ok := s.sources.(ports.ContentMediaPossessionSources); ok {
		source, err = scoped.PossessionSourceFor(ctx, kind, state.digest, state.size)
	} else {
		source, err = s.sources.PossessionSource(ctx, state.digest, state.size)
	}
	if err != nil || source == nil {
		return nil, err
	}
	defer source.Close()
	mac, hash := hmac.New(sha256.New, state.nonce), sha256.New()
	reader := io.TeeReader(&contentProofReader{ctx: ctx, reader: io.LimitReader(source, state.size+1)}, io.MultiWriter(mac, hash))
	file, err := s.media.Stage(ctx, actor, state.filename, false, reader)
	if err != nil {
		return nil, err
	}
	if file.Size != state.size || !hmac.Equal(hash.Sum(nil), state.digest) || !hmac.Equal(mac.Sum(nil), claimed) || ctx.Err() != nil {
		_ = s.media.Discard(file)
		return nil, ctx.Err()
	}
	return &file, nil
}

// contentProofReader 在每次读取前响应取消，底层 source 的关闭由验证任务负责。
type contentProofReader struct {
	ctx    context.Context
	reader io.Reader
}

// Read 向 buffer 填充候选字节，超时不能继续生成成功证明。
func (r *contentProofReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
