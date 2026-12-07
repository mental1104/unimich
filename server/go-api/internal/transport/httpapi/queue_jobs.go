package httpapi

import (
	"bytes"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
	"strings"
)

// queueJobDelete 校验 actor 的 r 路径及 failed DTO 后清空等待作业；向 w 返回无正文 204。
// 原入口要求 JSON 对象，缺失正文和显式 null/字符串/数字均不能转成默认值后触发清理。
func (s *Server) queueJobDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	name := chi.URLParam(r, "name")
	if err := queueNameValidation(name); err != nil {
		return err
	}
	failed, err := queueDeleteBody(r)
	if err != nil {
		return err
	}
	if err := s.manualJobs.EmptyQueueJobs(r.Context(), name, failed); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// queueNameValidation 保留原 name 枚举错误正文；name 无效时返回完整枚举列表，不把用户输入嵌入消息。
func queueNameValidation(name string) error {
	if domain.ValidQueueName(name) {
		return nil
	}
	values := domain.QueueNames()
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = `"` + value + `"`
	}
	return &domain.ValidationFault{Issues: []domain.ValidationIssue{{Code: "invalid_value", Values: values, Path: []string{"name"}, Message: "Invalid option: expected one of " + strings.Join(quoted, "|")}}}
}

// queueTypeIssue 为 path 的 expected/received 生成原 Zod 类型问题；path 为空切片表示正文对象，不接受 nil 路径。
func queueTypeIssue(expected, received string, path []string) error {
	return &domain.ValidationFault{Issues: []domain.ValidationIssue{{Code: "invalid_type", Expected: expected, Path: path, Message: "Invalid input: expected " + expected + ", received " + received}}}
}

// queueJSONType 仅根据合法 JSON 的首字节返回诊断类型；raw 缺失表示 undefined，不泄露字段值。
func queueJSONType(raw []byte) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "undefined"
	}
	switch raw[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 'n':
		return "null"
	case 't', 'f':
		return "boolean"
	default:
		return "number"
	}
}

// queueDeleteBody 从 r 读取最多 10MiB 的 JSON 对象；failed 仅接受布尔值，缺失时 false，未知键忽略。
// 返回精确已知类型错误；失败发生在 Redis 写入前，不会用错误输入触发 drain。
func queueDeleteBody(r *http.Request) (bool, error) {
	value, err := queueOptionalBoolBody(r, "failed")
	return value != nil && *value, err
}

// queueOptionalBoolBody 从 r 读取受限对象并精确校验 field；字段缺失返回 nil，非法类型在队列写入前返回原问题详情。
func queueOptionalBoolBody(r *http.Request, field string) (*bool, error) {
	var raw []byte
	var err error
	if r.Body != nil {
		raw, err = io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
		if err != nil {
			return nil, invalidBody()
		}
	}
	if len(raw) > 10*1024*1024 {
		return nil, &domain.Fault{Kind: domain.TooLarge, Message: "request entity too large"}
	}
	if queueJSONType(raw) != "object" {
		return nil, queueTypeIssue("object", queueJSONType(raw), []string{})
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, invalidBody()
	}
	value, exists := fields[field]
	if !exists {
		return nil, nil
	}
	if queueJSONType(value) != "boolean" {
		return nil, queueTypeIssue("boolean", queueJSONType(value), []string{field})
	}
	var failed bool
	if err = json.Unmarshal(value, &failed); err != nil {
		return nil, invalidBody()
	}
	return &failed, nil
}

// queueJobSearch 向 w 返回 actor 有权读取的实际任务；r 的重复 status 保留数组，单值才按逗号拆分。
func (s *Server) queueJobSearch(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	name := chi.URLParam(r, "name")
	if !domain.ValidQueueName(name) {
		return invalidBody()
	}
	statuses := r.URL.Query()["status"]
	if len(statuses) == 1 {
		statuses = strings.Split(statuses[0], ",")
	}
	for _, value := range statuses {
		switch value {
		case "active", "failed", "completed", "delayed", "waiting", "paused":
		default:
			return invalidBody()
		}
	}
	rows, err := s.manualJobs.QueueJobs(r.Context(), name, statuses)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, rows)
	return nil
}
