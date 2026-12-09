// Package license 保留原版许可签名算法与公开密钥；本适配器不签发许可，也不改变产品安装身份。
package license

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"strings"
)

// publicKeys 来自原版 ConfigRepository，由 generate-license-reference.mjs 生成；仅包含公开验证密钥。
//
//go:embed public-keys.json
var publicKeys []byte

// Verifier 持有当前环境的原版 RSA 验证公钥，不支持请求或环境变量覆盖密钥。
type Verifier struct{ client, server *rsa.PublicKey }

// New 按原 IMMICH_ENV 规则选择公钥：缺省或 production 使用生产密钥，其余原受支持环境使用测试密钥。
// environment 是原部署环境名称；返回不可变验证器，公开密钥损坏时返回解析错误而不放宽校验。
func New(environment string) (*Verifier, error) {
	var groups map[string]map[string]string
	if e := json.Unmarshal(publicKeys, &groups); e != nil {
		return nil, e
	}
	mode := "staging"
	if environment == "" || environment == "production" {
		mode = "production"
	}
	keys := make([]*rsa.PublicKey, 0, 2)
	for _, kind := range []string{"client", "server"} {
		encoded, e := base64.StdEncoding.DecodeString(groups[mode][kind])
		if e != nil {
			return nil, e
		}
		block, _ := pem.Decode(encoded)
		if block == nil {
			return nil, x509.IncorrectPasswordError
		}
		value, e := x509.ParsePKIXPublicKey(block.Bytes)
		if e != nil {
			return nil, e
		}
		key, ok := value.(*rsa.PublicKey)
		if !ok {
			return nil, x509.IncorrectPasswordError
		}
		keys = append(keys, key)
	}
	return &Verifier{client: keys[0], server: keys[1]}, nil
}

// signatureBytes 模拟 Node Buffer.from(value,'base64') 的宽松解码：接受 URL 字母、忽略非字母字符并在等号截断。
// value 是未可信激活码；返回解出的签名字节，任何无法构成签名的输入由 RSA 校验拒绝。
func signatureBytes(value string) []byte {
	var clean strings.Builder
	for _, c := range value {
		if c == '=' {
			break
		}
		switch {
		case c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/':
			clean.WriteRune(c)
		case c == '-':
			clean.WriteByte('+')
		case c == '_':
			clean.WriteByte('/')
		}
	}
	raw := clean.String()
	if len(raw)%4 == 1 {
		raw = raw[:len(raw)-1]
	}
	result, _ := base64.RawStdEncoding.DecodeString(raw)
	return result
}

// Verify 验证原 key 的 SHA-256/PKCS#1 v1.5 签名；serverOnly 为真时只接受服务端公钥，否则依次尝试两类公钥。
// activation 为客户端提交的原激活码，不记录、不持久化解码后的签名；失败返回 false。
func (v *Verifier) Verify(key, activation string, serverOnly bool) bool {
	sum := sha256.Sum256([]byte(key))
	signature := signatureBytes(activation)
	if !serverOnly && rsa.VerifyPKCS1v15(v.client, crypto.SHA256, sum[:], signature) == nil {
		return true
	}
	return rsa.VerifyPKCS1v15(v.server, crypto.SHA256, sum[:], signature) == nil
}
