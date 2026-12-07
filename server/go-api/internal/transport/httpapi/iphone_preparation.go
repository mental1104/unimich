package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
)

// iphonePreparationProgress 返回管理员实时状态；未知错误沿用原方法级消息，不暴露路径或指纹。
func (s *Server) iphonePreparationProgress(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	out, e := s.iphonePreparation.Progress(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to get progress")
	}
	writeJSON(w, 200, out)
	return nil
}

// iphonePreparationBody 校验 r 的命令与默认 5000 的整数上限；未知键剥离，问题按原字段顺序累积。
// 返回 command/limit；错误不创建任务或修复控制记录。
func iphonePreparationBody(r *http.Request) (string, int, error) {
	var raw []byte
	var e error
	if r.Body != nil {
		raw, e = io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
		if e != nil {
			return "", 0, e
		}
	}
	if len(raw) > 10*1024*1024 {
		return "", 0, &domain.Fault{Kind: domain.TooLarge, Message: "request entity too large"}
	}
	if queueJSONType(raw) != "object" {
		return "", 0, queueTypeIssue("object", queueJSONType(raw), []string{})
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return "", 0, invalidBody()
	}
	var command string
	_ = json.Unmarshal(fields["command"], &command)
	issues := []domain.ValidationIssue{}
	if !oneOf(command, "start", "continue", "pause", "resume", "retry") {
		issues = append(issues, operationEnumIssue([]string{"start", "continue", "pause", "resume", "retry"}, []any{"command"}))
	}
	limit := 5000
	if value, exists := fields["limit"]; exists {
		n, more := futoInteger(value, []any{"limit"}, 1, 5000)
		issues = append(issues, more...)
		// Zod 的 safeint 越界仍继续执行 min/max；保留第二条字段范围错误。
		if len(more) > 0 && more[0].Origin == "int" {
			bound, yes := float64(5000), true
			issue := domain.ValidationIssue{Origin: "number", Code: "too_big", Maximum: &bound, Inclusive: &yes, JSONPath: []any{"limit"}, Message: "Too big: expected number to be <=5000"}
			if n < 0 {
				bound = 1
				issue.Code = "too_small"
				issue.Maximum = nil
				issue.Minimum = &bound
				issue.Message = "Too small: expected number to be >=1"
			}
			issues = append(issues, issue)
		}
		if len(more) == 0 {
			limit = int(n)
		}
	}
	if len(issues) > 0 {
		return "", 0, hlsValidation(issues)
	}
	return command, limit, nil
}

// iphonePreparationCommand 在原管理员 queue.update 门禁后执行有界命令，真实消费仍由原 worker 完成。
func (s *Server) iphonePreparationCommand(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	command, limit, e := iphonePreparationBody(r)
	if e != nil {
		return e
	}
	out, e := s.iphonePreparation.Command(r.Context(), command, limit)
	if e != nil {
		return futoIntegrationError(e, "Failed to command")
	}
	writeJSON(w, 200, out)
	return nil
}
