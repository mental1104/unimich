package application

import (
	"encoding/json"
	"os"
	"testing"
)

// TestMaintenanceJWTReference 对照原 JOSE 的合成令牌，覆盖 NumericDate、可选载荷、三种 HMAC 与关键头边界。
// 夹具密钥是公开固定测试值；HTTP 与真实服务重启另由独立客户端验收，不以本测试替代。
func TestMaintenanceJWTReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/maintenance-jwt.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Secret string `json:"secret"`
		Cases  []struct {
			Label, Token string
			Valid        bool
			Payload      json.RawMessage
		} `json:"cases"`
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	service := &Maintenance{secret: fixture.Secret, active: true}
	for _, test := range fixture.Cases {
		t.Run(test.Label, func(t *testing.T) {
			payload, err := service.Login(test.Token)
			if (err == nil) != test.Valid {
				t.Fatalf("valid=%v, expected=%v", err == nil, test.Valid)
			}
			if test.Valid {
				var actual, expected any
				_ = json.Unmarshal(payload, &actual)
				_ = json.Unmarshal(test.Payload, &expected)
				a, _ := json.Marshal(actual)
				b, _ := json.Marshal(expected)
				if string(a) != string(b) {
					t.Fatal("JWT payload changed")
				}
			}
		})
	}
}
