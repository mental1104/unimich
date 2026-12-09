package futosession

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"hash"
	"regexp"
	"strings"
	"time"
)

// Verifier 校验原 session-secret 签发的 JWT，兼容原对称 HS256/384/512，拒绝 none 与其他密钥类型。
type Verifier struct{}

// tokenShape 对齐原 JWS 的无填充 base64url 三段，不允许空白或多余分隔符。
var tokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)

// equalSubject 保留 JS strict primitive equality，不能用 JSON 结构相等接受两个不同对象 subject。
func equalSubject(a, b json.RawMessage) bool {
	var left, right any
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return false
	}
	switch value := left.(type) {
	case string:
		other, ok := right.(string)
		return ok && value == other
	case float64:
		other, ok := right.(float64)
		return ok && value == other
	case bool:
		other, ok := right.(bool)
		return ok && value == other
	case nil:
		return right == nil
	default:
		return false
	}
}

// Verify 在 ctx 下使用 secret 原 hex 字节校验 token 的签名、subject、exp/nbf；所有失败只返回 false，不输出令牌。
func (v *Verifier) Verify(ctx context.Context, token string, secret, subject json.RawMessage) bool {
	if ctx.Err() != nil || !tokenShape.MatchString(token) {
		return false
	}
	var config map[string]json.RawMessage
	if json.Unmarshal(secret, &config) != nil {
		return false
	}
	var secretHex string
	rawSecret := config["secret"]
	if len(rawSecret) == 0 || rawSecret[0] != '"' || json.Unmarshal(rawSecret, &secretHex) != nil {
		return false
	}
	end := 0
	for end+1 < len(secretHex) {
		if _, e := hex.DecodeString(secretHex[end : end+2]); e != nil {
			break
		}
		end += 2
	}
	key, e := hex.DecodeString(secretHex[:end])
	if e != nil {
		return false
	}
	parts := strings.Split(token, ".")
	header, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		return false
	}
	var algorithm struct {
		Algorithm string `json:"alg"`
	}
	if json.Unmarshal(header, &algorithm) != nil {
		return false
	}
	var digest func() hash.Hash
	switch algorithm.Algorithm {
	case "HS256":
		digest = sha256.New
	case "HS384":
		digest = sha512.New384
	case "HS512":
		digest = sha512.New
	default:
		return false
	}
	signature, e := base64.RawURLEncoding.DecodeString(parts[2])
	if e != nil {
		return false
	}
	mac := hmac.New(digest, key)
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return false
	}
	payload, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return false
	}
	claims := map[string]json.RawMessage{}
	if json.Unmarshal(payload, &claims) != nil || !equalSubject(claims["sub"], subject) {
		return false
	}
	now := float64(time.Now().Unix())
	for _, field := range []string{"exp", "nbf"} {
		raw, exists := claims[field]
		if !exists {
			continue
		}
		var value any
		if json.Unmarshal(raw, &value) != nil {
			return false
		}
		number, ok := value.(float64)
		if !ok {
			return false
		}
		if field == "exp" && now >= number || field == "nbf" && now < number {
			return false
		}
	}
	return true
}
