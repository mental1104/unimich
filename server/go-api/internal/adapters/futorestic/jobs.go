package futorestic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// RunFutoRestic 在 ctx 下运行原冻结工具，args 为应用静态命令选项，秘密只通过环境传递。
// 两条实际输出流按完整行解码；events 回调串行执行，返回原 JSON 结果，非零退出保留真实退出码。
func (c *Client) RunFutoRestic(ctx context.Context, p domain.FutoResticParameters, args []string, events func(json.RawMessage)) ([]json.RawMessage, error) {
	override, e := c.store.FutoConnectionsOverride(ctx)
	if e != nil {
		return nil, e
	}
	connections := float64(0)
	if override != nil {
		connections = float64(*override)
	} else {
		connections, _ = c.resolver.Resolve(ctx, p.Placement)
	}
	pack, e := c.resolver.PackSize(ctx, p.Placement)
	if e != nil {
		return nil, e
	}
	options := []string{"--json", "--option", "rest.connections=" + strconv.FormatFloat(connections, 'f', -1, 64), "--cache-dir", c.cache}
	if pack != nil && len(args) > 0 && (args[0] == "backup" || args[0] == "prune") {
		options = append(options, "--pack-size", strconv.Itoa(*pack))
	}
	trace := domain.FutoSupportTraceFromContext(ctx)
	if trace != nil {
		options = append(options, "--verbose=2")
	}
	options = append(options, args...)
	command := exec.CommandContext(ctx, c.tool, options...)
	command.Env = append(resticEnvironment(), "RESTIC_PASSWORD="+p.Password, "RESTIC_REPOSITORY="+p.Endpoint)
	stdout, e := command.StdoutPipe()
	if e != nil {
		return nil, e
	}
	stderr, e := command.StderrPipe()
	if e != nil {
		return nil, e
	}
	if e = command.Start(); e != nil {
		return nil, errors.New("Restic process could not start")
	}
	var mutex sync.Mutex
	rows := []json.RawMessage{}
	var readers sync.WaitGroup
	// 读取完整行，不用 Scanner 的默认长度上限截断真实文件列表；stdout 结果和回调由同一锁保护。
	read := func(stream io.Reader, output bool) {
		defer readers.Done()
		reader := bufio.NewReader(stream)
		for {
			line, err := reader.ReadBytes('\n')
			// 支持日志在原普通日志解析/采样之前保存完整行，空行也保留；只传命令名，不传参数和环境。
			if trace != nil && len(line) > 0 {
				name := "stderr"
				if output {
					name = "stdout"
				}
				commandName := ""
				if len(args) > 0 {
					commandName = args[0]
				}
				trace.Record(commandName, name, strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r"))
			}
			line = bytes.TrimSpace(line)
			if len(line) > 0 {
				raw := append(json.RawMessage(nil), line...)
				if !json.Valid(raw) {
					raw, _ = domain.FutoJSON(map[string]string{"message_type": "raw", "message": string(line)})
				}
				mutex.Lock()
				if output {
					rows = append(rows, raw)
				}
				if events != nil {
					events(raw)
				}
				mutex.Unlock()
			}
			if err != nil {
				return
			}
		}
	}
	readers.Add(2)
	go read(stdout, true)
	go read(stderr, false)
	readers.Wait()
	e = command.Wait()
	if ctx.Err() != nil {
		return rows, ctx.Err()
	}
	if e != nil {
		var exited *exec.ExitError
		if errors.As(e, &exited) {
			return rows, &domain.FutoResticExit{Code: exited.ExitCode()}
		}
		return rows, errors.New("Restic process failed")
	}
	return rows, nil
}
