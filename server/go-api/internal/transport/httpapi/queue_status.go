package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// queueStatusGet 校验 r 的原 name 枚举，向 w 返回 actor 管理范围内的真实队列状态及对应全局进度。
func (s *Server) queueStatusGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	name := chi.URLParam(r, "name")
	if err := queueNameValidation(name); err != nil {
		return err
	}
	result, err := s.manualJobs.QueueStatus(r.Context(), name)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

// queueStatusList 向 w 返回原枚举顺序的队列列表；actor 已通过管理员和 queue.read 检查，r 提供取消上下文。
func (s *Server) queueStatusList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, err := s.manualJobs.Queues(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, rows)
	return nil
}

// queueStatusLegacy 向 w 返回旧 /jobs 的真实 counts/status 映射；actor 已通过管理员和 job.read 检查。
func (s *Server) queueStatusLegacy(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, err := s.manualJobs.LegacyQueues(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, rows)
	return nil
}

// queueStatusUpdate 校验 actor 的现代管理员请求，r 中可选 isPaused 只接受 JSON 布尔；w 返回真实修改后状态。
func (s *Server) queueStatusUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	name := chi.URLParam(r, "name")
	if err := queueNameValidation(name); err != nil {
		return err
	}
	paused, err := queueOptionalBoolBody(r, "isPaused")
	if err != nil {
		return err
	}
	result, err := s.manualJobs.UpdateQueue(r.Context(), name, paused)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}
