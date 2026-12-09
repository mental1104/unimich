package workerthumbnails

import (
	"context"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"os/exec"
)

// workerVideoPass 执行原固定ffmpeg/nice命令的一遍，诊断有界；ctx取消时等待此进程退出，不删除原业务文件。
func (s *VideoRenderer) workerVideoPass(ctx context.Context, input, output string, command ports.WorkerVideoCommand, extra []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	args := append([]string{"-n", "10", s.binary}, command.InputOptions...)
	args = append(args, "-i", input, "-y")
	args = append(args, command.OutputOptions...)
	args = append(args, extra...)
	args = append(args, output)
	process := exec.CommandContext(ctx, s.nice, args...)
	// 原fluent-ffmpeg继承worker环境；保留LIBVA/CUDA/驱动库等既有设置，不因迁移破坏硬件选择。
	process.Env = os.Environ()
	diagnostics := &imageDiagnostics{}
	process.Stdout = diagnostics
	process.Stderr = diagnostics
	if err := process.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("worker video ffmpeg: %w: %s", err, diagnostics.String())
	}
	return nil
}

// RenderWorkerVideo 保留原一遍/两遍执行和passlog命名；只有第二遍成功才尝试删除两个自有passlog，删除错误不改业务成功。
func (s *VideoRenderer) RenderWorkerVideo(ctx context.Context, input, output string, command ports.WorkerVideoCommand) error {
	if !command.TwoPass {
		return s.workerVideoPass(ctx, input, output, command, nil)
	}
	if err := s.workerVideoPass(ctx, input, "/dev/null", command, []string{"-pass", "1", "-passlogfile", output, "-f", "null"}); err != nil {
		return err
	}
	if err := s.workerVideoPass(ctx, input, output, command, []string{"-pass", "2", "-passlogfile", output}); err != nil {
		return err
	}
	_ = os.Remove(output + "-0.log")
	_ = os.Remove(output + "-0.log.mbtree")
	return nil
}

var _ ports.WorkerVideoRenderer = (*VideoRenderer)(nil)
