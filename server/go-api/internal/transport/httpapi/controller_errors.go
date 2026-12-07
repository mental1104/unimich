package httpapi

import (
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"regexp"
)

// controllerPathParameter 只归一化注册模式的参数名，不解码用户路径或改变路由匹配。
var controllerPathParameter = regexp.MustCompile(`\{[^{}]+\}`)

// controllerError 在原ErrorInterceptor相同边界翻译控制器的未知错误；method/path必须是注册时的固定模式。
// maintenance选择覆盖方法名；已知HTTP业务/校验错误原样保留，鉴权和全局body parser不调用此适配器。
// 清单外入口保留原错误以回退通用500，不猜测方法名，也不将依赖错误文本暴露给客户端。
func controllerError(err error, method, path string, maintenance bool) error {
	if err == nil {
		return nil
	}
	var fault *domain.Fault
	var validation *domain.ValidationFault
	if errors.As(err, &fault) || errors.As(err, &validation) {
		return err
	}
	key := method + " " + controllerPathParameter.ReplaceAllString(path, "{}")
	message := ""
	if maintenance {
		message = maintenanceRouteErrors[key]
	}
	if message == "" {
		message = controllerRouteErrors[key]
	}
	if message == "" {
		return err
	}
	return &domain.Fault{Kind: domain.Internal, Message: message}
}
