// content-compute 是受信Mac/Windows上的只读字节流计算程序；不连接数据库或存储路径。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"

	"github.com/mental1104/immich/server/internal/adapters/contentremote"
)

// main 在显式--stdio下运行现有v1指纹算法，退出关闭流；诊断不包含原片或摘要。
func main() {
	if len(os.Args) != 2 || os.Args[1] != "--stdio" {
		fmt.Fprintln(os.Stderr, "Usage: content-compute --stdio")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	// 每个批次独占一个进程；限制并行度和软内存，不更改系统级资源或休眠配置。
	runtime.GOMAXPROCS(2)
	debug.SetMemoryLimit(512 * 1024 * 1024)
	releaseSleep, err := preventComputeSleep()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot hold remote compute awake")
		os.Exit(1)
	}
	defer releaseSleep()
	if err := contentremote.Serve(ctx, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "Remote content computation stopped")
		os.Exit(1)
	}
}
