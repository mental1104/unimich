package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
	"strings"
)

// queueLegacyCommand 校验 r 的原路径和 command/force 对象后执行旧管理命令；actor 必须已通过 job.create 管理员鉴权。
func (s *Server) queueLegacyCommand(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	name := chi.URLParam(r, "name")
	if err := queueNameValidation(name); err != nil {
		return err
	}
	command, force, err := queueLegacyBody(r)
	if err != nil {
		return err
	}
	result, err := s.manualJobs.LegacyQueueCommand(r.Context(), name, command, force)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

// queueLegacyBody 从 r 读取原有枚举和可选布尔值；积累原顺序的 DTO 问题，未知字段剥离，不接受隐式布尔转换。
func queueLegacyBody(r *http.Request) (string, *bool, error) {
	var raw []byte
	var err error
	if r.Body != nil {
		raw, err = io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
		if err != nil {
			return "", nil, invalidBody()
		}
	}
	if len(raw) > 10*1024*1024 {
		return "", nil, &domain.Fault{Kind: domain.TooLarge, Message: "request entity too large"}
	}
	if queueJSONType(raw) != "object" {
		return "", nil, queueTypeIssue("object", queueJSONType(raw), []string{})
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return "", nil, invalidBody()
	}
	commands := []string{"start", "pause", "resume", "empty", "clear-failed"}
	command := ""
	_ = json.Unmarshal(fields["command"], &command)
	valid := false
	for _, value := range commands {
		valid = valid || command == value
	}
	issues := []domain.ValidationIssue{}
	if !valid {
		quoted := make([]string, len(commands))
		for i, v := range commands {
			quoted[i] = `"` + v + `"`
		}
		issues = append(issues, domain.ValidationIssue{Code: "invalid_value", Values: commands, Path: []string{"command"}, Message: "Invalid option: expected one of " + strings.Join(quoted, "|")})
	}
	var force *bool
	if value, exists := fields["force"]; exists {
		if queueJSONType(value) != "boolean" {
			issues = append(issues, domain.ValidationIssue{Code: "invalid_type", Expected: "boolean", Path: []string{"force"}, Message: "Invalid input: expected boolean, received " + queueJSONType(value)})
		} else {
			var flag bool
			if json.Unmarshal(value, &flag) != nil {
				return "", nil, invalidBody()
			}
			force = &flag
		}
	}
	if len(issues) > 0 {
		return "", nil, &domain.ValidationFault{Issues: issues}
	}
	return command, force, nil
}
