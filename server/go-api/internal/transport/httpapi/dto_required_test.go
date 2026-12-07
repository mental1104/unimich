package httpapi

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestRequiredDTOBoundary 检查协议中的缺失/null/false与精确字段名边界，避免反射解码改变合法值或只报告第一个错误。
func TestRequiredDTOBoundary(t *testing.T) {
	var dto struct {
		Name    *string  `json:"name" required:"true"`
		Enabled *bool    `json:"enabled" required:"true"`
		IDs     []string `json:"ids" required:"true"`
		Role    *string  `json:"role" required:"true" enum:"read|write|admin"`
		Folder  *string  `json:"folderId" required:"true" nullable:"true"`
	}
	// 缺失字段必须按源DTO声明顺序一起返回；错误大小写不能补齐必填字段。
	for _, body := range []string{`{}`, `{"Name":"ignored","Enabled":false}`} {
		err := decode(httptest.NewRequest("POST", "/", strings.NewReader(body)), &dto)
		var fault *domain.ValidationFault
		if !errors.As(err, &fault) || len(fault.Issues) != 5 {
			t.Fatalf("missing aggregate validation: %v", err)
		}
		for index, name := range []string{"name", "enabled", "ids", "role", "folderId"} {
			if !reflect.DeepEqual(fault.Issues[index].JSONPath, []any{name}) {
				t.Fatalf("wrong ordered path: %+v", fault.Issues[index])
			}
		}
	}
	valid := `{"name":"","enabled":false,"ids":[],"role":"read","folderId":null,"unknown":1}`
	if err := decode(httptest.NewRequest("POST", "/", strings.NewReader(valid)), &dto); err != nil {
		t.Fatal(err)
	}
	if dto.Enabled == nil || *dto.Enabled || dto.Folder != nil || dto.IDs == nil {
		t.Fatal("valid false/null/empty array changed")
	}
	issues := dtoRequiredIssues(json.RawMessage(`{"name":null,"enabled":false,"ids":["ok",7,null],"role":"bad","folderId":null}`), reflect.TypeOf(dto), []any{})
	if len(issues) != 4 || !reflect.DeepEqual(issues[1].JSONPath, []any{"ids", 1}) || !reflect.DeepEqual(issues[2].JSONPath, []any{"ids", 2}) || issues[3].Code != "invalid_value" {
		t.Fatalf("wrong array paths or enum: %+v", issues)
	}
}

// TestRequiredRawAndQueryBoundary 验证可空字段只允许显式null、重复查询键仍是数组、根数组和日期缺失明细不丢失。
func TestRequiredRawAndQueryBoundary(t *testing.T) {
	err := requiredInput(map[string]json.RawMessage{}, inputRequirement{Name: "folderId", Type: "string", Nullable: true}, inputRequirement{Name: "date", Type: "string", Label: "ISO 8601 datetime string"})
	var fault *domain.ValidationFault
	if !errors.As(err, &fault) || len(fault.Issues) != 2 || fault.Issues[1].Message != "Invalid input: expected ISO 8601 datetime string, received undefined" {
		t.Fatalf("wrong missing detail: %v", err)
	}
	if err = requiredInput(map[string]json.RawMessage{"folderId": json.RawMessage("null")}, inputRequirement{Name: "folderId", Type: "string", Nullable: true}); err != nil {
		t.Fatal(err)
	}
	err = requiredQuery(httptest.NewRequest("GET", "/?id=a&id=b", nil), inputRequirement{Name: "id", Type: "string"})
	if !errors.As(err, &fault) || fault.Issues[0].Message != "Invalid input: expected string, received array" {
		t.Fatalf("repeated query changed: %v", err)
	}
	var rows []domain.PersonShareDelete
	err = decode(httptest.NewRequest("DELETE", "/", strings.NewReader(`{}`)), &rows)
	if !errors.As(err, &fault) || fault.Issues[0].Expected != "array" || len(fault.Issues[0].JSONPath) != 0 {
		t.Fatalf("wrong root array detail: %v", err)
	}
}
