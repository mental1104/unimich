package futorestic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// init 仅在合成HOME标识下作为真实子进程记录环境，先于测试框架解析业务命令参数退出。
func init() {
	home := os.Getenv("HOME")
	if filepath.Base(home) != "unimich-restic-environment1970" {
		return
	}
	data, err := json.Marshal(os.Environ())
	if err != nil || os.WriteFile(filepath.Join(home, "environment.json"), data, 0600) != nil {
		os.Exit(2)
	}
	arguments, err := json.Marshal(os.Args[1:])
	if err != nil || os.WriteFile(filepath.Join(home, "arguments.json"), arguments, 0600) != nil {
		os.Exit(2)
	}
	fmt.Print(`[]`)
	os.Exit(0)
}

// environmentConfig 只为实际子进程验证提供固定配置，不读取数据库或执行配置写入。
type environmentConfig struct{}

// FutoBandwidth 返回未设置的固定带宽；本测试不模拟真实配置持久化。
func (environmentConfig) FutoBandwidth(context.Context) (*domain.FutoBandwidth, error) {
	return nil, nil
}

// SetFutoBandwidth 不写入状态；该夹具只允许作为命令适配器只读依赖。
func (environmentConfig) SetFutoBandwidth(context.Context, domain.FutoBandwidth) error { return nil }

// FutoConnectionsOverride 选择固定连接数，避免测试接触发现服务。
func (environmentConfig) FutoConnectionsOverride(context.Context) (*int, error) {
	value := 2
	return &value, nil
}

// SetFutoConnectionsOverride 不修改外部配置。
func (environmentConfig) SetFutoConnectionsOverride(context.Context, *int) error { return nil }

// FutoPlacements 返回空放置；该测试不参与拓扑解析。
func (environmentConfig) FutoPlacements(context.Context) ([]domain.FutoPlacement, error) {
	return nil, nil
}

// environmentResolver 提供固定原pack选项或拓扑错误，不访问发现服务。
type environmentResolver struct{ failure error }

// Resolve 返回固定连接数，测试中的显式override不依赖该值。
func (environmentResolver) Resolve(context.Context, domain.FutoPlacement) (float64, string) {
	return 2, "fixture"
}

// PackSize 返回4MiB；failure用于验证未知拓扑在启动进程前失败。
func (r environmentResolver) PackSize(context.Context, domain.FutoPlacement) (*int, error) {
	value := 4
	return &value, r.failure
}

// TestActualResticChildEnvironment 通过真实进程验证命令白名单及pack参数，父AWS/数据库/冲突密码不泄入。
func TestActualResticChildEnvironment(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "unimich-restic-environment1970")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("AWS_ACCESS_KEY_ID", "must-not-inherit1970")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "must-not-inherit1970")
	t.Setenv("DB_PASSWORD", "must-not-inherit1970")
	t.Setenv("RESTIC_PASSWORD", "wrong-parent-password1970")
	t.Setenv("RESTIC_REPOSITORY", "wrong-parent-repository1970")
	client := New(executable, home, environmentConfig{}, environmentResolver{})
	for _, operation := range []string{"init", "snapshots", "backup", "prune", "forget", "version"} {
		t.Run(operation, func(t *testing.T) {
			ctx := context.Background()
			switch operation {
			case "init":
				err = client.Init(ctx, "synthetic-repository1970", "synthetic-password1970", domain.FutoPlacement{})
			case "version":
				if !client.Available(ctx) {
					t.Fatal("executable incorrectly reported missing")
				}
			default:
				_, err = client.RunFutoRestic(ctx, domain.FutoResticParameters{Endpoint: "synthetic-repository1970", Password: "synthetic-password1970"}, []string{operation}, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(home, "environment.json"))
			if err != nil {
				t.Fatal(err)
			}
			var actual []string
			if err := json.Unmarshal(data, &actual); err != nil {
				t.Fatal(err)
			}
			expected := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
			if operation != "version" {
				expected = append(expected, "RESTIC_PASSWORD=synthetic-password1970", "RESTIC_REPOSITORY=synthetic-repository1970")
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Fatal("Restic child environment differs from original whitelist")
			}
			data, err = os.ReadFile(filepath.Join(home, "arguments.json"))
			if err != nil {
				t.Fatal(err)
			}
			var arguments []string
			if err := json.Unmarshal(data, &arguments); err != nil {
				t.Fatal(err)
			}
			found := false
			for i, argument := range arguments {
				if argument == "--pack-size" {
					found = true
					if i+1 >= len(arguments) || arguments[i+1] != "4" {
						t.Fatal("pack size was not preserved")
					}
				}
			}
			if found != (operation == "backup" || operation == "prune") {
				t.Fatal("pack option added to wrong command")
			}
		})
	}
}

// TestUnknownTopologyDoesNotStartRestic 即使有连接数override，未知放置也应在init/查询启动前返回原错误。
func TestUnknownTopologyDoesNotStartRestic(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "unimich-restic-environment1970")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	failure := errors.New("Unknown site 'absent1970'")
	client := New(executable, home, environmentConfig{}, environmentResolver{failure: failure})
	if err := client.Init(context.Background(), "synthetic1970", "synthetic1970", domain.FutoPlacement{}); err != failure {
		t.Fatal("initialization did not preserve topology failure")
	}
	if _, err := client.RunFutoRestic(context.Background(), domain.FutoResticParameters{}, []string{"snapshots"}, nil); err != failure {
		t.Fatal("query did not preserve topology failure")
	}
	if _, err := os.Stat(filepath.Join(home, "environment.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Restic started despite topology failure")
	}
}
