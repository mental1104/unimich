package domain

// FutoOnboardingKey 限定本组引导操作可读取/写入的原配置键，不允许 HTTP 调用者任意选择数据库键。
type FutoOnboardingKey string

const (
	FutoRecoveryKey      FutoOnboardingKey = "encryption-key"
	FutoKeyConfirmed     FutoOnboardingKey = "onboarded-key"
	FutoExtraSkipped     FutoOnboardingKey = "skipped-onboarding-extra-config"
	FutoTelemetryConsent FutoOnboardingKey = "telemetry"
	FutoRestoreContinue  FutoOnboardingKey = "restore-awaiting-continue"
)
