package panorama

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// Start 在ctx下检查已有状态并启动固定Go渲染子进程，mode只能为mp4/hls。
// ctx只约束启动确认等待；已启动渲染不因客户端断开而取消，管道和Wait由后台回收协程独占。
func (f *Files) Start(ctx context.Context, p domain.PanoramaReference, mode string, position float64, executable string) (domain.PanoramaState, error) {
	if e := f.validate(p); e != nil {
		return "", e
	}
	if mode != "mp4" && mode != "hls" {
		return "", errors.New("invalid panorama worker mode")
	}
	if !finite(position) || position < 0 {
		return "", errors.New("Invalid playback position")
	}
	var state domain.PanoramaState
	var e error
	if mode == "hls" {
		previous := metadata(p)
		if position > 0 && previous != nil && previous.State == domain.PanoramaFailed {
			return domain.PanoramaFailed, nil
		}
		state, e = f.streamGenerationState(ctx, p, position)
	} else {
		state, e = f.Inspect(ctx, p)
	}
	if e != nil {
		return "", e
	}
	if state == domain.PanoramaReady || state == domain.PanoramaProcessing {
		return state, nil
	}
	if e = os.MkdirAll(p.Root, 0777); e != nil {
		return "", e
	}
	if e = ctx.Err(); e != nil {
		return "", e
	}
	command := exec.Command(executable, "--panorama-render", mode, p.Root, p.Key, p.Input)
	stdout, e := command.StdoutPipe()
	if e != nil {
		return "", e
	}
	command.Stderr = io.Discard
	if e = command.Start(); e != nil {
		return "", e
	}
	ack := make(chan domain.PanoramaState, 1)
	done := make(chan error, 1)
	// 保留尾部识别跨块STARTED/CACHED；确认后仍排空管道，恰好一次Wait，避免遗留僵尸进程。
	go func() {
		tail := ""
		sent := false
		buffer := make([]byte, 4096)
		for {
			n, e := stdout.Read(buffer)
			if n > 0 {
				tail += string(buffer[:n])
				if len(tail) > 1024 {
					tail = tail[len(tail)-1024:]
				}
				if !sent {
					if strings.Contains(tail, "STARTED") {
						ack <- domain.PanoramaProcessing
						sent = true
					} else if strings.Contains(tail, "CACHED") {
						ack <- domain.PanoramaReady
						sent = true
					}
				}
			}
			if e != nil {
				break
			}
		}
		done <- command.Wait()
	}()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case state := <-ack:
		return state, nil
	case e := <-done:
		// ACK与退出可能同时就绪；与原finish settled规则一样，已确认启动结果优先。
		select {
		case state := <-ack:
			return state, nil
		default:
		}
		var exit *exec.ExitError
		if errors.As(e, &exit) && exit.ExitCode() == 75 {
			for i := 0; i < 10; i++ {
				var current domain.PanoramaState
				var readError error
				if mode == "hls" {
					current, readError = f.streamGenerationState(ctx, p, position)
				} else {
					current, readError = f.Inspect(ctx, p)
				}
				if readError == nil && (current == domain.PanoramaReady || current == domain.PanoramaProcessing) {
					return current, nil
				}
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(25 * time.Millisecond):
				}
			}
			if mode == "hls" {
				if current, e := f.InspectStream(ctx, p); e == nil && current == domain.PanoramaReady {
					return current, nil
				}
			}
			return domain.PanoramaState("busy"), nil
		}
		if e == nil {
			return domain.PanoramaReady, nil
		}
		return "", errors.New("Preview worker failed")
	case <-timer.C:
		return "", errors.New("Preview worker did not start")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// streamGenerationState 复现原按位置申请窗口规则；ready但前方不足十二秒时允许申请下一批。
func (f *Files) streamGenerationState(ctx context.Context, p domain.PanoramaReference, position float64) (domain.PanoramaState, error) {
	r := metadata(p)
	state, e := f.InspectStream(ctx, p)
	if e != nil {
		return "", e
	}
	if r != nil && r.Complete && state == domain.PanoramaReady {
		return state, nil
	}
	if r != nil && r.GeneratedSeconds != nil && *r.GeneratedSeconds >= position+12 && state == domain.PanoramaReady {
		return state, nil
	}
	active, e := f.Inspect(ctx, p)
	if e != nil {
		return "", e
	}
	if active == domain.PanoramaProcessing {
		return active, nil
	}
	return domain.PanoramaIdle, nil
}

// WorkerExit 是唯一内部Go媒体子进程入口，不加载API配置/数据库或开启HTTP监听。
// args为mode/root/key/input，均由父服务已授权引用生成；返回75保留原非阻塞锁繁忙语义。
func WorkerExit(args []string) int {
	if len(args) != 4 || (args[0] != "mp4" && args[0] != "hls") || args[1] == "" || !cacheKey.MatchString(args[2]) || args[3] == "" {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if e := os.MkdirAll(args[1], 0777); e != nil {
		return 1
	}
	lock, e := os.OpenFile(args[1]+string(os.PathSeparator)+"render.lock", os.O_CREATE|os.O_RDWR, 0666)
	if e != nil {
		return 1
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		if errors.Is(e, syscall.EWOULDBLOCK) || errors.Is(e, syscall.EAGAIN) {
			return 75
		}
		return 1
	}
	f := NewFiles(args[1])
	p := domain.PanoramaReference{Root: args[1], Key: args[2], Input: args[3]}
	tools := DefaultTools(os.Getenv("IMMICH_FORK_INSTA360_SDK_DIR"))
	if args[0] == "mp4" {
		e = f.RenderMP4(ctx, p, tools, os.Stdout)
	} else {
		e = f.RenderStream(ctx, p, tools, os.Getenv("IMMICH_FORK_INSTA360_RENDER_DEVICE"), os.Stdout)
	}
	if e != nil {
		_, _ = io.WriteString(os.Stderr, "Insta360 panorama worker failed key="+p.Key+"\n")
		return 1
	}
	return 0
}
