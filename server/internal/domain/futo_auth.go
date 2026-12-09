package domain

import "encoding/json"

// FutoCloudBackendID 保留原默认云后端身份，不因 Go 重构或产品改名替换。
const FutoCloudBackendID = "d0368cdd-39ae-40e1-91d6-d81815c65c7e"

// FutoAuthFailure 表示原认证流程中带 reason 或特殊 HTTP 状态的错误，不保存远端凭据。
type FutoAuthFailure struct {
	Status          int
	Message, Reason string
}

// Error 只返回客户端已知消息，不序列化提供方返回的令牌或内部连接详情。
func (e *FutoAuthFailure) Error() string { return e.Message }

// FutoProviderFailure 仅保留实际提供方 HTTP 状态，供原 404→410 语义判断，不持有响应秘密。
type FutoProviderFailure struct{ Status int }

// Error 返回稳定诊断，不包含远端正文或认证头。
func (e *FutoProviderFailure) Error() string { return "backup authentication provider request failed" }

// FutoTicketInput 是原受保护仓库操作，RepositoryID 为本地索引身份，不能误当远端仓库 ID。
type FutoTicketInput struct{ Action, RepositoryID string }

// FutoCloudIdentity 保留原 cloud JSON 可选/未知字段；UserID 的原始类型供会话严格比较使用。
type FutoCloudIdentity struct {
	AccessToken, UserID json.RawMessage
	Raw                 json.RawMessage
}
