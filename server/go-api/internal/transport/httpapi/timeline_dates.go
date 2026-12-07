package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
)

// timelineDateProgress 返回原全局只读账本；未知错误保留原控制器方法级消息，不泄露底层数据。
func (s *Server) timelineDateProgress(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.timelineDates.Progress(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to get progress")
	}
	writeJSON(w, 200, value)
	return nil
}

// timelineDateBody 校验原 command 枚举及可选非 null UUID；积累原字段顺序的问题并剥离未知字段。
func timelineDateBody(r *http.Request) (string, *string, error) {
	var raw []byte
	var e error
	if r.Body != nil {
		raw, e = io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
		if e != nil {
			return "", nil, e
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
	var command string
	_ = json.Unmarshal(fields["command"], &command)
	issues := []domain.ValidationIssue{}
	if !oneOf(command, "start", "pause", "resume", "retry") {
		issues = append(issues, operationEnumIssue([]string{"start", "pause", "resume", "retry"}, []any{"command"}))
	}
	var id *string
	if value, exists := fields["assetId"]; exists {
		if queueJSONType(value) != "string" {
			issues = append(issues, operationTypeIssue("string", value, []any{"assetId"}))
		} else {
			var text string
			_ = json.Unmarshal(value, &text)
			if !presetUUIDPattern.MatchString(text) {
				issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/" + presetUUIDPattern.String() + "/", JSONPath: []any{"assetId"}, Message: "Invalid UUID"})
			} else {
				id = &text
			}
		}
	}
	if len(issues) > 0 {
		return "", nil, hlsValidation(issues)
	}
	return command, id, nil
}

// timelineDateCommand 只管理日期固化叶子节点；真实写入交给原 worker，错误读取不伪造回滚已生效命令。
func (s *Server) timelineDateCommand(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	command, id, e := timelineDateBody(r)
	if e != nil {
		return e
	}
	value, e := s.timelineDates.Command(r.Context(), command, id)
	if e != nil {
		return futoIntegrationError(e, "Failed to command")
	}
	writeJSON(w, 200, value)
	return nil
}
