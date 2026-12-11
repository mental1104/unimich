package application

import (
	"context"
	"encoding/hex"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// ContentProofMaxFileBytes 采用 JSON 可精确表示的最大整数，不按照片/视频大小跳过预检。
// 验证始终流式执行；加一读取不会溢出 int64。
const ContentProofMaxFileBytes int64 = 1<<53 - 1

type contentProofJob struct {
	actor   string
	expires time.Time
	reply   ContentProofProgress
}

// ContentProofProgress 不暴露其他用户的资产或来源，成功只返回本次 actor 的上传结果。
type ContentProofProgress struct {
	Status string `json:"status"`
	ID     string `json:"id,omitempty"`
}

// StartVerification 将长验证与 HTTP 请求寿命分离。同一挑战重试仅查询原任务，不能重复创建资产。
func (s *ContentProofs) StartVerification(ctx context.Context, actor domain.Actor, id, proof string, created, modified time.Time, favorite, hidden bool, motionID *string, requestedVisibility ...string) (ContentProofProgress, error) {
	visibility := "timeline"
	if hidden {
		visibility = "hidden"
	}
	if len(requestedVisibility) > 0 && requestedVisibility[0] != "" {
		visibility = requestedVisibility[0]
		if visibility != "timeline" && visibility != "hidden" && visibility != "archive" && visibility != "locked" {
			return ContentProofProgress{}, fault(domain.Invalid, "Invalid content visibility")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if job := s.jobs[id]; job != nil && job.actor == actor.User.ID && actor.SharedLink == nil && job.expires.After(time.Now()) {
		return job.reply, nil
	}
	state, ok := s.challenges[id]
	if !ok || !state.large || state.actor != actor.User.ID || actor.SharedLink != nil || !state.expires.After(time.Now()) {
		return ContentProofProgress{}, fault(domain.Missing, "Content challenge unavailable")
	}
	if s.closing || s.active[actor.User.ID] || len(s.active) >= 2 {
		delete(s.challenges, id)
		return ContentProofProgress{}, fault(domain.Unavailable, "Content verification busy; retry preflight")
	}
	claimed, err := hex.DecodeString(proof)
	if err != nil || len(claimed) != 32 {
		return ContentProofProgress{}, fault(domain.Invalid, "Invalid content proof")
	}
	if err = ctx.Err(); err != nil {
		return ContentProofProgress{}, err
	}
	delete(s.challenges, id)
	job := &contentProofJob{actor: actor.User.ID, expires: time.Now().Add(24 * time.Hour), reply: ContentProofProgress{Status: "processing"}}
	s.jobs[id] = job
	s.active[actor.User.ID] = true
	s.wg.Add(1)
	go s.runVerification(actor, state, claimed, job, created, modified, favorite, visibility, motionID)
	return job.reply, nil
}

// Verification 仅允许原账号轮询；过期或重启遗失的任务要求重新预检，绝不推断为需要传原片。
func (s *ContentProofs) Verification(actor domain.Actor, id string) (ContentProofProgress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job := s.jobs[id]
	if actor.SharedLink != nil || job == nil || job.actor != actor.User.ID || !job.expires.After(time.Now()) {
		return ContentProofProgress{}, fault(domain.Missing, "Content verification unavailable; retry preflight")
	}
	return job.reply, nil
}

// verificationBudget 给本地磁盘实读留出按大小增长的有界预算，超时只允许重试，不退回原片上传。
func verificationBudget(size int64) time.Duration {
	seconds := size/(8*1024*1024) + 5
	if seconds > 24*60*60 {
		seconds = 24 * 60 * 60
	}
	return time.Duration(seconds) * time.Second
}

func (s *ContentProofs) runVerification(actor domain.Actor, state contentChallengeState, claimed []byte, job *contentProofJob, created, modified time.Time, favorite bool, visibility string, motionID *string) {
	defer s.wg.Done()
	ctx, cancel := context.WithTimeout(s.ctx, verificationBudget(state.size))
	defer cancel()
	reply := ContentProofProgress{Status: "retry-required"}
	file, err := s.verifyFile(ctx, actor, state, claimed)
	if file != nil {
		retained := false
		defer func() {
			if !retained {
				_ = s.media.Discard(*file)
			}
		}()
		result, keep, cause := s.media.Upload(ctx, actor, domain.MediaCreate{File: *file, CreatedAt: created, ModifiedAt: modified, Favorite: favorite, Visibility: visibility, MotionID: motionID})
		retained = keep
		if cause == nil {
			reply = ContentProofProgress{Status: result.Status, ID: result.ID}
		}
	} else {
		// 错误证明和未命中占用相同、只由公开文件大小决定的窗口，防止目录存在性侧信道。
		// 已证明持有的成功结果可以提前返回；IO/取消错误不能被当成允许重复传输。
		if err == nil {
			reply.Status = "upload-required"
		}
		<-ctx.Done()
		if s.ctx.Err() != nil {
			reply.Status = "retry-required"
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	job.reply = reply
	job.expires = time.Now().Add(time.Hour)
	delete(s.active, actor.User.ID)
}
