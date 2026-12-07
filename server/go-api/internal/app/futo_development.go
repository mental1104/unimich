package app

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/futostate"
	"github.com/mental1104/immich/server/go-api/internal/application"
)

// bindFutoDevelopment 在启动受理前绑定原环境开关；state/各服务借用到进程关闭，不在运行中更换回调。
// reset 按原顺序清表后重建真实身份、配置、计划、任务及集成；bootstrap 内部失败仍由引导状态报告。
func bindFutoDevelopment(onboarding *application.FutoOnboarding, environment string, state *futostate.State, bootstrap *application.FutoBootstrap, configuration *application.FutoConfiguration, schedules *application.FutoSchedules, jobs *application.FutoJobs, integrations *application.FutoIntegrations) {
	onboarding.SetDevelopmentReset(environment != "production" && state != nil, func(ctx context.Context) error {
		if e := state.TruncateDevelopment(ctx); e != nil {
			return e
		}
		bootstrap.Run(ctx, func(ctx context.Context) error {
			if e := state.Initialize(ctx); e != nil {
				return e
			}
			if e := configuration.Bootstrap(ctx); e != nil {
				return e
			}
			if e := schedules.Reinitialize(ctx); e != nil {
				return e
			}
			if e := jobs.Reinitialize(ctx); e != nil {
				return e
			}
			return integrations.RefreshPaths(ctx)
		})
		return nil
	})
}
