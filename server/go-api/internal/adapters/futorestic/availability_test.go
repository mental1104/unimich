package futorestic

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// init 仅在测试子进程模式下模拟 version；提前退出以免 testing 把业务参数当作测试标志。
func init() {
	// 子进程只收到原白名单环境，测试模式使用允许的合成HOME标识，不为测试放宽运行时环境。
	home := filepath.Base(os.Getenv("HOME"))
	if !strings.HasPrefix(home, "unimich-restic-version1970-") {
		return
	}
	mode := strings.TrimPrefix(home, "unimich-restic-version1970-")
	if mode == "exit" {
		os.Exit(7)
	}
	if mode == "valid" {
		fmt.Print(`{"message_type":"version","version":"fixture1970","go_version":"fixture","go_os":"linux","go_arch":"amd64"}`)
	} else {
		fmt.Print(`{}`)
	}
	os.Exit(0)
}

// TestAvailabilityCache 区分缺失、执行/解析失败，并固定只有成功解析才缓存的原规则。
func TestAvailabilityCache(t *testing.T) {
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	missing := filepath.Join(t.TempDir(), "missing-restic1970")
	client := New(missing, "", nil, nil)
	if client.Available(context.Background()) {
		t.Fatal("Missing Restic reported available")
	}
	t.Setenv("HOME", filepath.Join(t.TempDir(), "unimich-restic-version1970-valid"))
	client.tool = executable
	if !client.Available(context.Background()) {
		t.Fatal("Valid version failed")
	}
	client.tool = missing
	if !client.Available(context.Background()) {
		t.Fatal("Successful version was not cached")
	}
	for _, mode := range []string{"invalid", "exit"} {
		t.Setenv("HOME", filepath.Join(t.TempDir(), "unimich-restic-version1970-"+mode))
		c := New(executable, "", nil, nil)
		if !c.Available(context.Background()) {
			t.Fatal("Non-ENOENT version error changed availability")
		}
		c.tool = missing
		if c.Available(context.Background()) {
			t.Fatal("Failed version was incorrectly cached")
		}
	}
}
