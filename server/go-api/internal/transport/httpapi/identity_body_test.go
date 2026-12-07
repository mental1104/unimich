package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestIdentityValidationFrozenErrors 比较冻结HTTP实际字段明细，防止只保持400状态而丢失原边界错误结构。
func TestIdentityValidationFrozenErrors(t *testing.T) {
	data, err := os.ReadFile("testdata/identity-validation.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Label, Kind, Mode string
			Body              json.RawMessage
			Issues            json.RawMessage
		}
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) != 9 {
		t.Fatal("Incomplete identity validation reference")
	}
	for _, sample := range fixture.Cases {
		t.Run(sample.Label, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/fixture", bytes.NewReader(sample.Body))
			var actual error
			switch sample.Kind {
			case "pin":
				_, actual = pinInput(r, sample.Mode)
			case "key":
				_, actual = keyInput(r, sample.Mode == "create")
			case "session":
				_, actual = sessionPendingInput(r)
			default:
				t.Fatal("Unknown reference kind")
			}
			var fault *domain.ValidationFault
			if !errors.As(actual, &fault) {
				t.Fatalf("Expected full validation issues: %v", actual)
			}
			encoded, err := json.Marshal(fault.Issues)
			if err != nil {
				t.Fatal(err)
			}
			var left, right any
			_ = json.Unmarshal(sample.Issues, &left)
			_ = json.Unmarshal(encoded, &right)
			if !reflect.DeepEqual(left, right) {
				t.Fatalf("Frozen validation detail differs: got %s", encoded)
			}
		})
	}
}
