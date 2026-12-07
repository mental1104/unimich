package application

import (
	"context"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// signupSetupStore 仅记录setup门禁是否读取管理员；其他数据库访问不属于本测试路径。
type signupSetupStore struct {
	ports.ServerInfoStore
	admin bool
	err   error
	calls int
}

// HasAdmin 返回本次夹具配置的管理员状态/错误，同时记录调用次数以验证开关短路。
func (s *signupSetupStore) HasAdmin(context.Context) (bool, error) { s.calls++; return s.admin, s.err }

// TestSetupGuardOrder 验证关闭初始化时不查询数据库，已有管理员拒绝，只有允许且空库时继续。
func TestSetupGuardOrder(t *testing.T) {
	for _, sample := range []struct {
		allow, admin bool
		storeError   bool
		denied       bool
		calls        int
	}{{false, false, true, true, 0}, {true, true, false, true, 1}, {true, false, false, false, 1}, {true, false, true, false, 1}} {
		store := &signupSetupStore{admin: sample.admin}
		if sample.storeError {
			store.err = errors.New("fixture database error")
		}
		service, e := NewServerInfo(store, nil, nil, ServerEnvironment{SetupAllowed: sample.allow}, nil)
		if e != nil {
			t.Fatal(e)
		}
		err := service.RequireSetupAvailable(context.Background())
		var fault *domain.Fault
		if store.calls != sample.calls {
			t.Fatal("setup guard did not short circuit")
		}
		if sample.denied {
			if !errors.As(err, &fault) || fault.Kind != domain.Invalid || fault.Message != "Admin setup is not available" {
				t.Fatalf("wrong setup denial: %v", err)
			}
		} else if sample.storeError {
			if !errors.Is(err, store.err) {
				t.Fatal("database failure hidden")
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

// signupPasswordStore 捕获注册写入值；数据库列的空密码状态不能被偷偷改为可登录的bcrypt哈希。
type signupPasswordStore struct {
	ports.IdentityStore
	password string
}

// UserByEmail 表示专用夹具中尚无该账号，保留应用层创建前的实际查询路径。
func (*signupPasswordStore) UserByEmail(context.Context, string) (domain.User, error) {
	return domain.User{}, ports.ErrNotFound
}

// CreateUser 捕获ctx/input/firstAdmin路径的密码写入状态，不执行外部写入，返回测试用户。
func (s *signupPasswordStore) CreateUser(ctx context.Context, input domain.NewUser, firstAdmin bool) (domain.User, error) {
	s.password = input.Password
	return domain.User{}, nil
}

// TestEmptyRegistrationPasswordPreserved 保留原版显式空密码列，非空弱密码仍执行现有bcrypt，不自行增加强度规则。
func TestEmptyRegistrationPasswordPreserved(t *testing.T) {
	for _, password := range []string{"", "a"} {
		store := &signupPasswordStore{}
		service := NewIdentity(store, nil, nil, nil)
		if _, err := service.SignUpAdmin(context.Background(), Registration{Email: "fixture@example.invalid", Name: "", Password: password}); err != nil {
			t.Fatal(err)
		}
		if password == "" && store.password != "" {
			t.Fatal("empty registration became login-capable")
		}
		if password != "" && (len(store.password) != 60 || store.password == password) {
			t.Fatal("nonempty registration was not hashed")
		}
	}
}
