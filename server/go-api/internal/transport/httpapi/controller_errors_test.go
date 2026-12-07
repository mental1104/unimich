package httpapi

import (
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"testing"
)

// TestControllerErrorMapping 验证真实控制器方法名、参数别名及未知入口回退，避免把底层细节放进500封套。
// t为测试运行器；期望来自原TypeScript的ErrorInterceptor/routeToErrorMessage。
func TestControllerErrorMapping(t *testing.T) {
	private := errors.New("synthetic private dependency detail")
	for _, row := range []struct{ method, path, message string }{
		{"PUT", "/api/albums/{id}/assets", "Failed to add assets to album"},
		{"PUT", "/api/albums/{albumID}/assets", "Failed to add assets to album"},
		{"DELETE", "/api/albums/{id}/assets", "Failed to remove asset from album"},
	} {
		got := controllerError(private, row.method, row.path, false)
		var fault *domain.Fault
		if !errors.As(got, &fault) || fault.Kind != domain.Internal || fault.Message != row.message {
			t.Fatalf("Unexpected controller error: %v", got)
		}
	}
	if controllerError(private, "GET", "/api/unknown-fixture", false) != private {
		t.Fatal("Unknown route changed")
	}
}

// TestControllerErrorPreservesHTTPFaults 保留显式业务500和校验/权限封套，不用方法名覆盖已经定义的协议错误。
// t为测试运行器；nil仍表示成功。
func TestControllerErrorPreservesHTTPFaults(t *testing.T) {
	for _, original := range []error{nil, &domain.Fault{Kind: domain.Invalid, Message: "Validation failed"}, &domain.Fault{Kind: domain.Forbidden, Message: "Forbidden"}, &domain.Fault{Kind: domain.Internal, Message: "Explicit internal operation error"}, &domain.ValidationFault{}} {
		if controllerError(original, "PUT", "/api/albums/{id}/assets", false) != original {
			t.Fatal("Known HTTP error changed")
		}
	}
}
