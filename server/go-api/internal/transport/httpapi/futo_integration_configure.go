package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// futoConfigureIntegration 验证原集成 DTO；cron 在 DTO 中仅为字符串，格式错误必须保留仓库/计划先写的原边界。
func (s *Server) futoConfigureIntegration(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	dto := domain.FutoIntegrationUpdate{}
	issues := []domain.ValidationIssue{}
	for _, key := range []string{"name", "worm", "cron", "dataFolders", "backupConfiguration", "libraries", "retentionPolicy", "paused", "repositoryId"} {
		raw, present := body[key]
		if !present && (key == "retentionPolicy" || key == "paused" || key == "repositoryId") {
			continue
		}
		switch key {
		case "name", "cron", "repositoryId":
			if queueJSONType(raw) != "string" {
				issues = append(issues, operationTypeIssue("string", raw, []any{key}))
				continue
			}
			var value string
			_ = json.Unmarshal(raw, &value)
			switch key {
			case "name":
				dto.Name = value
			case "cron":
				dto.Cron = value
			case "repositoryId":
				dto.RepositoryID = &value
			}
		case "worm", "backupConfiguration", "paused":
			if queueJSONType(raw) != "boolean" {
				issues = append(issues, operationTypeIssue("boolean", raw, []any{key}))
				continue
			}
			var value bool
			_ = json.Unmarshal(raw, &value)
			switch key {
			case "worm":
				dto.Worm = value
			case "backupConfiguration":
				dto.BackupConfiguration = value
			case "paused":
				dto.Paused = &value
			}
		case "dataFolders", "libraries":
			if queueJSONType(raw) != "array" {
				issues = append(issues, operationTypeIssue("array", raw, []any{key}))
				continue
			}
			var values []json.RawMessage
			_ = json.Unmarshal(raw, &values)
			out := []string{}
			for index, raw := range values {
				if queueJSONType(raw) != "string" {
					issues = append(issues, operationTypeIssue("string", raw, []any{key, index}))
					continue
				}
				var value string
				_ = json.Unmarshal(raw, &value)
				out = append(out, value)
			}
			if key == "dataFolders" {
				dto.DataFolders = out
			} else {
				dto.Libraries = out
			}
		case "retentionPolicy":
			var invalid []domain.ValidationIssue
			dto.RetentionPolicy, invalid = futoRetentionPolicy(raw)
			issues = append(issues, invalid...)
		}
	}
	if e = hlsValidation(issues); e != nil {
		return e
	}
	id, e := s.futoIntegrations.Configure(r.Context(), dto)
	if e != nil {
		return futoIntegrationError(e, "Failed to configure immich integration")
	}
	writeJSON(w, 201, struct {
		RepositoryID string `json:"repositoryId"`
	}{id})
	return nil
}
