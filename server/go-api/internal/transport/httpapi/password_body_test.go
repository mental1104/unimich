package httpapi

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestPasswordChangeWrongTypeLength 验证原校验器在类型错误后仍对数值length执行最小长度检查。
// body仅含合成输入；错误顺序必须先类型后长度，不将值回显到诊断中。
func TestPasswordChangeWrongTypeLength(t *testing.T) {
	for _, sample := range []struct {
		body   string
		origin string
	}{{`[]`, "array"}, {`[1]`, "array"}, {`[1,2,3,4,5,6,7,8]`, ""}, {`{"length":0}`, "unknown"}, {`{"length":3}`, "unknown"}, {`{"length":8}`, ""}, {`{"length":"0"}`, ""}, {`null`, ""}, {`false`, ""}, {`0`, ""}} {
		_, _, err := passwordChangeInput(httptest.NewRequest("POST", "/", strings.NewReader(`{"password":"old","newPassword":`+sample.body+`}`)))
		var fault *domain.ValidationFault
		if !errors.As(err, &fault) || len(fault.Issues) == 0 || fault.Issues[0].Code != "invalid_type" {
			t.Fatal("missing original type issue")
		}
		count := 1
		if sample.origin != "" {
			count = 2
		}
		if len(fault.Issues) != count {
			t.Fatal("wrong independent length issue count")
		}
		if count == 2 {
			got, _ := json.Marshal(fault.Issues[1])
			want, _ := json.Marshal(passwordMinimumIssue(sample.origin))
			if string(got) != string(want) {
				t.Fatal("wrong original length issue")
			}
		}
	}
}

// TestPasswordChangeUTF16Boundary 验证原UTF-16八单位边界；两个astral字符虽然UTF-8有八字节，仍必须拒绝。
func TestPasswordChangeUTF16Boundary(t *testing.T) {
	for _, sample := range []struct {
		next  string
		valid bool
	}{{"", false}, {"1234567", false}, {"📷📷", false}, {"📷📷📷x", false}, {"12345678", true}, {"📷📷📷📷", true}} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{"password":"old","newPassword":"`+sample.next+`","invalidateSessions":false}`))
		old, next, err := passwordChangeInput(r)
		if sample.valid {
			if err != nil || old != "old" || next != sample.next {
				t.Fatalf("valid password boundary rejected: %v", err)
			}
		} else {
			var fault *domain.ValidationFault
			if !errors.As(err, &fault) || len(fault.Issues) != 1 || fault.Issues[0].Code != "too_small" || fault.Issues[0].Minimum == nil || *fault.Issues[0].Minimum != 8 {
				t.Fatal("missing original string boundary")
			}
		}
	}
}

// TestPasswordChangeAggregatesOptionalTypeError 验证可选布尔字段也保留类型错误，且未知字段不影响合法输入。
func TestPasswordChangeAggregatesOptionalTypeError(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"password":false,"newPassword":3,"invalidateSessions":[]}`))
	_, _, err := passwordChangeInput(r)
	var fault *domain.ValidationFault
	if !errors.As(err, &fault) || len(fault.Issues) != 3 {
		t.Fatalf("missing complete validation: %v", err)
	}
	for index, name := range []string{"password", "newPassword", "invalidateSessions"} {
		if fault.Issues[index].JSONPath[0] != name {
			t.Fatal("wrong schema order")
		}
	}
	for _, body := range []string{`{"password":"","newPassword":"12345678","unknown":true}`, `{"password":"","newPassword":"12345678","invalidateSessions":true}`} {
		if _, _, err = passwordChangeInput(httptest.NewRequest("POST", "/", strings.NewReader(body))); err != nil {
			t.Fatal(err)
		}
	}
}
