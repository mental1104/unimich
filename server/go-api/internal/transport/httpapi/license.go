package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"regexp"
)

// licensePattern 保留上游 IM(SV|CL) 大小写与八组四字符要求；品牌改名不改变许可协议。
var licensePattern = regexp.MustCompile(`^IM(SV|CL)(-[\dA-Za-z]{4}){8}$`)

// licenseRoutes 注册原六个入口；用户 scope 与管理员 scope 保持独立。
func (s *Server) licenseRoutes(r chi.Router) {
	for _, serverOnly := range []bool{false, true} {
		path, scope := "/api/users/me/license", "userLicense"
		if serverOnly {
			path, scope = "/api/server/license", "serverLicense"
		}
		for _, method := range []string{"GET", "PUT", "DELETE"} {
			permission := map[string]string{"GET": "read", "PUT": "update", "DELETE": "delete"}[method]
			s.route(r, method, path, scope+"."+permission, serverOnly, s.licenseEndpoint(serverOnly, method))
		}
	}
}

// licenseEndpoint 固定 serverOnly 和 method，避免请求参数改变许可作用域；验证字段后调用真实签名和存储用例。
func (s *Server) licenseEndpoint(serverOnly bool, method string) endpoint {
	return func(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
		switch method {
		case "GET":
			value, e := s.licenses.Get(r.Context(), actor, serverOnly)
			if e != nil {
				return e
			}
			writeJSON(w, 200, value)
		case "DELETE":
			if e := s.licenses.Delete(r.Context(), actor, serverOnly); e != nil {
				return e
			}
			w.WriteHeader(204)
		case "PUT":
			var raw json.RawMessage
			if e := decode(r, &raw); e != nil {
				return e
			}
			if queueJSONType(raw) != "object" {
				return hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
			}
			var object map[string]json.RawMessage
			_ = json.Unmarshal(raw, &object)
			input := domain.LicenseInput{}
			issues := []domain.ValidationIssue{}
			for _, key := range []string{"licenseKey", "activationKey"} {
				value := object[key]
				if queueJSONType(value) != "string" {
					issues = append(issues, operationTypeIssue("string", value, []any{key}))
					continue
				}
				var text string
				_ = json.Unmarshal(value, &text)
				if key == "licenseKey" {
					input.LicenseKey = text
					if !licensePattern.MatchString(text) {
						issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "regex", Pattern: `/^IM(SV|CL)(-[\dA-Za-z]{4}){8}$/`, JSONPath: []any{key}, Message: `Invalid string: must match pattern /^IM(SV|CL)(-[\dA-Za-z]{4}){8}$/`})
					}
				} else {
					input.ActivationKey = text
				}
			}
			if e := hlsValidation(issues); e != nil {
				return e
			}
			value, e := s.licenses.Set(r.Context(), actor, serverOnly, input)
			if e != nil {
				return e
			}
			writeJSON(w, 200, value)
		}
		return nil
	}
}
