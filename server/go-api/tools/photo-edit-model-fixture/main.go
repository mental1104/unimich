// 合成模型协议夹具，只在显式photoeditwrite1970专用HOME运行；读取合成图片并返回固定已登记JSON，不连接网络或读取登录配置。
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// message 是夹具唯一接受的JSON-RPC信封；Params仅在固定method分支转换为具体结构。
type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// main 验证显式CLI参数和隔离HOME后运行协议；错误只输出固定ASCII文本，绝不打印模型或图片内容。
func main() {
	if e := serve(); e != nil {
		fmt.Fprintln(os.Stderr, "Synthetic model fixture failed")
		os.Exit(1)
	}
}

// serve 处理initialize/thread/start/turn/start/turn/interrupt，逐次核对真实输入文件并只写本次合成wire账本。
func serve() error {
	if len(os.Args) != 4 || os.Args[1] != "app-server" || os.Args[2] != "--listen" || os.Args[3] != "stdio://" {
		return fmt.Errorf("invalid arguments")
	}
	home := os.Getenv("CODEX_HOME")
	if !filepath.IsAbs(home) || !strings.HasPrefix(filepath.Base(filepath.Dir(home)), "photoeditwrite1970-") || filepath.Base(home) != "model" {
		return fmt.Errorf("invalid synthetic home")
	}
	log, e := os.OpenFile(filepath.Join(home, "wire.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer log.Close()
	output, ledger := json.NewEncoder(os.Stdout), json.NewEncoder(log)
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 4096), 2*1024*1024)
	for scanner.Scan() {
		var frame message
		if e = json.Unmarshal(scanner.Bytes(), &frame); e != nil {
			return e
		}
		if len(frame.ID) == 0 {
			continue
		}
		switch frame.Method {
		case "initialize":
			e = output.Encode(struct {
				ID     json.RawMessage `json:"id"`
				Result struct{}        `json:"result"`
			}{ID: frame.ID})
		case "thread/start":
			e = output.Encode(map[string]any{"id": frame.ID, "result": map[string]any{"thread": map[string]string{"id": "synthetic-thread"}}})
		case "turn/interrupt":
			e = output.Encode(map[string]any{"id": frame.ID, "result": struct{}{}})
		case "turn/start":
			var parameters struct {
				ThreadID string                        `json:"threadId"`
				Input    []struct{ Type, Path string } `json:"input"`
				Schema   struct {
					Properties map[string]json.RawMessage `json:"properties"`
				} `json:"outputSchema"`
			}
			if e = json.Unmarshal(frame.Params, &parameters); e != nil {
				return e
			}
			hashes := []string{}
			for _, item := range parameters.Input {
				if item.Type != "localImage" {
					continue
				}
				if !strings.Contains(item.Path, "/workbench/") {
					return fmt.Errorf("unowned image")
				}
				bytes, e := os.ReadFile(item.Path)
				if e != nil || len(bytes) == 0 {
					return fmt.Errorf("missing input")
				}
				digest := sha256.Sum256(bytes)
				hashes = append(hashes, hex.EncodeToString(digest[:]))
			}
			if len(hashes) < 1 || len(hashes) > 3 {
				return fmt.Errorf("invalid input count")
			}
			kind := "review"
			if _, ok := parameters.Schema.Properties["render"]; ok {
				kind = "plan"
			}
			if e = ledger.Encode(struct {
				Kind   string   `json:"kind"`
				Images []string `json:"images"`
			}{kind, hashes}); e != nil {
				return e
			}
			if e = output.Encode(map[string]any{"id": frame.ID, "result": map[string]any{"turn": map[string]string{"id": "synthetic-turn"}}}); e != nil {
				return e
			}
			_ = output.Encode(map[string]any{"method": "item/reasoning/summaryTextDelta", "params": map[string]any{"threadId": parameters.ThreadID, "turnId": "synthetic-turn", "itemId": "summary", "summaryIndex": 0, "delta": "Synthetic public summary"}})
			time.Sleep(75 * time.Millisecond)
			mode, _ := os.ReadFile(filepath.Join(home, "mode"))
			// 只在专项明确设置hold时等待释放；HTTP客户端据此观察第一个任务运行、第二个排队及重复重试。
			// gate属于当前合成HOME，30秒硬上限防止失败夹具永久占用；进程仍按默认SIGTERM退出。
			if strings.TrimSpace(string(mode)) == "hold" {
				if e := os.WriteFile(filepath.Join(home, "active-gate"), []byte("owned synthetic active gate"), 0600); e != nil {
					return e
				}
				deadline := time.Now().Add(30 * time.Second)
				for {
					if _, e := os.Stat(filepath.Join(home, "release")); e == nil {
						break
					}
					if time.Now().After(deadline) {
						return fmt.Errorf("synthetic gate timeout")
					}
					time.Sleep(20 * time.Millisecond)
				}
				_ = os.Remove(filepath.Join(home, "active-gate"))
				mode, _ = os.ReadFile(filepath.Join(home, "mode"))
			}
			status := "completed"
			if strings.TrimSpace(string(mode)) == "failed" {
				status = "failed"
			} else {
				result, e := os.ReadFile(filepath.Join(home, kind+".json"))
				if e != nil || !json.Valid(result) {
					return fmt.Errorf("invalid fixture result")
				}
				if e = output.Encode(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": parameters.ThreadID, "turnId": "synthetic-turn", "item": map[string]string{"id": "answer", "type": "agentMessage", "text": string(result)}}}); e != nil {
					return e
				}
			}
			e = output.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": parameters.ThreadID, "turn": map[string]any{"id": "synthetic-turn", "status": status, "error": nil}}})
		default:
			return fmt.Errorf("unsupported method")
		}
		if e != nil {
			return e
		}
	}
	return scanner.Err()
}
