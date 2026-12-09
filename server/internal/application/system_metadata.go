package application

import "context"

// PublicUsersEnabled 在 ctx 下读取有效配置，保留数据库与显式配置文件两种原来源。
func (s *ServerInfo) PublicUsersEnabled(ctx context.Context) (bool, error) {
	config, e := s.Configuration(ctx, "user", false)
	if e != nil {
		return false, e
	}
	value, _ := configValue(config, "server", "publicUsers").(bool)
	return value, nil
}

// SetAdminOnboarding 保存已由传输层授权、校验的 value；ctx 控制写入，不广播原实现没有的事件。
func (s *ServerInfo) SetAdminOnboarding(ctx context.Context, value bool) error {
	return s.store.SaveAdminOnboarding(ctx, value)
}
