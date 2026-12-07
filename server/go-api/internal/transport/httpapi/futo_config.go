package httpapi

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// futoQuietHours 保留原 HH:MM-HH:MM 格式；跨日及起止相同都由原正则允许。
var futoQuietHours = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d-([01]\d|2[0-3]):[0-5]\d$`)

// futoConfigRoutes 保留原仅管理员、默认 all 权限 scope 的两个配置端点。
func (s *Server) futoConfigRoutes(r chi.Router) {
	s.route(r, "GET", "/api/futo-backups/config", "all", true, s.futoGetConfig)
	s.route(r, "PUT", "/api/futo-backups/config", "all", true, s.futoUpdateConfig)
}

// futoGetConfig 返回当前原配置投影；actor 已由原管理员门禁授权。
func (s *Server) futoGetConfig(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.futoConfig.Get(r.Context())
	if e != nil {
		return e
	}
	writeJSON(w, 200, value)
	return nil
}

// futoInteger 检查 path 的必需 JSON number/int 及原安全整数和范围；不接受字符串数值或 bool。
func futoInteger(raw json.RawMessage, path []any, minimum, maximum float64) (float64, []domain.ValidationIssue) {
	if queueJSONType(raw) != "number" {
		return 0, []domain.ValidationIssue{operationTypeIssue("number", raw, path)}
	}
	value, _ := strconv.ParseFloat(string(raw), 64)
	issue := domain.ValidationIssue{JSONPath: path}
	yes := true
	if math.IsInf(value, 0) {
		issue.Code = "invalid_type"
		issue.Expected = "number"
		issue.Received = "Infinity"
		issue.Message = "Invalid input: expected number, received number"
		return value, []domain.ValidationIssue{issue}
	}
	if math.Trunc(value) != value {
		issue.Code = "invalid_type"
		issue.Expected = "int"
		issue.Format = "safeint"
		issue.Message = "Invalid input: expected int, received number"
		return value, []domain.ValidationIssue{issue}
	}
	if value > 9007199254740991 || value < -9007199254740991 {
		bound := float64(9007199254740991)
		issue.Origin = "int"
		issue.Inclusive = &yes
		issue.Note = "Integers must be within the safe integer range."
		if value < 0 {
			bound = -bound
			issue.Code = "too_small"
			issue.Minimum = &bound
			issue.Message = "Too small: expected int to be >=-9007199254740991"
		} else {
			issue.Code = "too_big"
			issue.Maximum = &bound
			issue.Message = "Too big: expected int to be <=9007199254740991"
		}
		return value, []domain.ValidationIssue{issue}
	}
	issue.Origin = "number"
	issue.Inclusive = &yes
	if value < minimum {
		issue.Code = "too_small"
		issue.Minimum = &minimum
		issue.Message = fmt.Sprintf("Too small: expected number to be >=%g", minimum)
		return value, []domain.ValidationIssue{issue}
	}
	if value > maximum {
		issue.Code = "too_big"
		issue.Maximum = &maximum
		issue.Message = fmt.Sprintf("Too big: expected number to be <=%g", maximum)
		return value, []domain.ValidationIssue{issue}
	}
	return value, nil
}

// futoUpdateConfig 验证原嵌套 DTO 并移除未知键；显式 connections:null 只删除 override，不覆盖带宽。
func (s *Server) futoUpdateConfig(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	update := domain.FutoConfigUpdate{}
	issues := []domain.ValidationIssue{}
	if raw, exists := body["bandwidth"]; exists {
		if queueJSONType(raw) != "object" {
			issues = append(issues, operationTypeIssue("object", raw, []any{"bandwidth"}))
		} else {
			var object map[string]json.RawMessage
			_ = json.Unmarshal(raw, &object)
			value, invalid := futoInteger(object["bytesPerSec"], []any{"bandwidth", "bytesPerSec"}, 0, 9007199254740991)
			issues = append(issues, invalid...)
			bandwidth := domain.FutoBandwidth{BytesPerSec: value}
			if raw, exists := object["quietHours"]; exists {
				if queueJSONType(raw) != "string" {
					issues = append(issues, operationTypeIssue("string", raw, []any{"bandwidth", "quietHours"}))
				} else {
					var text string
					_ = json.Unmarshal(raw, &text)
					if !futoQuietHours.MatchString(text) {
						issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "regex", Pattern: `/^([01]\d|2[0-3]):[0-5]\d-([01]\d|2[0-3]):[0-5]\d$/`, JSONPath: []any{"bandwidth", "quietHours"}, Message: "Invalid quiet hours, expected HH:MM-HH:MM"})
					}
					bandwidth.QuietHours = &text
				}
			}
			update.Bandwidth = &bandwidth
		}
	}
	if raw, exists := body["connections"]; exists {
		update.ConnectionsPresent = true
		if queueJSONType(raw) != "null" {
			value, invalid := futoInteger(raw, []any{"connections"}, 1, 128)
			issues = append(issues, invalid...)
			n := int(value)
			update.Connections = &n
		}
	}
	if e := hlsValidation(issues); e != nil {
		return e
	}
	value, e := s.futoConfig.Update(r.Context(), update)
	if e != nil {
		return e
	}
	writeJSON(w, 200, value)
	return nil
}
