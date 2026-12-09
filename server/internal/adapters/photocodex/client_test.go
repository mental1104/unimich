package photocodex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestMain 仅在明确的app-server参数下运行合成协议子进程；普通m运行测试，不连接模型或访问个人配置。
func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == "app-server" && os.Args[2] == "--listen" && os.Args[3] == "stdio://" {
		os.Exit(protocolFixture())
	}
	os.Exit(m.Run())
}

// fixtureMessage 是协议替身消费的有限信封；只写当前CODEX_HOME的合成wire日志。
type fixtureMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Error  json.RawMessage `json:"error"`
}

// protocolFixture 用真实stdin/stdout执行合成RPC，返回退出码；不读取任何认证文件或连接网络。
func protocolFixture() int {
	home := os.Getenv("CODEX_HOME")
	mode, _ := os.ReadFile(filepath.Join(home, "mode"))
	if string(mode) == "ignore-termination" {
		signal.Ignore(syscall.SIGTERM)
	}
	log, e := os.OpenFile(filepath.Join(home, "wire.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		return 2
	}
	defer log.Close()
	starts, e := os.OpenFile(filepath.Join(home, "starts"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		return 2
	}
	_, _ = fmt.Fprintln(starts, os.Getpid())
	_ = starts.Close()
	encoder := json.NewEncoder(os.Stdout)
	var reverse []fixtureMessage
	var interactive json.RawMessage
	denials := 0
	threads := 0
	reader := bufio.NewScanner(os.Stdin)
	for reader.Scan() {
		line := append([]byte(nil), reader.Bytes()...)
		_, _ = log.Write(append(line, '\n'))
		var request fixtureMessage
		if json.Unmarshal(line, &request) != nil {
			return 3
		}
		if request.Method == "" {
			if len(request.Error) > 0 && len(interactive) > 0 {
				denials++
				if denials == 2 {
					_ = encoder.Encode(map[string]any{"id": interactive, "result": map[string]bool{"denied": true}})
				}
			}
			continue
		}
		switch request.Method {
		case "thread/start":
			threads++
			if string(mode) == "bad-thread" {
				_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]any{"thread": map[string]string{"ID": "wrong-case"}}})
			} else {
				_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]any{"thread": map[string]string{"id": fmt.Sprintf("thread-%d", threads)}}})
			}
		case "turn/start":
			var parameters struct {
				ThreadID string `json:"threadId"`
			}
			if json.Unmarshal(request.Params, &parameters) != nil {
				return 4
			}
			if string(mode) == "bad-turn" {
				_ = encoder.Encode(map[string]any{"method": "item/reasoning/summaryTextDelta", "params": map[string]any{"threadId": parameters.ThreadID, "turnId": "turn-1", "itemId": "reason", "summaryIndex": 0, "delta": "started"}})
				_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]any{"turn": map[string]string{"ID": "wrong-case"}}})
				continue
			}
			if string(mode) != "events-before-ack" {
				_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]any{"turn": map[string]string{"id": "turn-1"}}})
			}
			if string(mode) == "exit-turn" {
				return fixtureExit()
			}
			_ = encoder.Encode(map[string]any{"method": "item/reasoning/textDelta", "params": map[string]any{"threadId": parameters.ThreadID, "turnId": "turn-1", "delta": "private-reasoning-not-public"}})
			_ = encoder.Encode(map[string]any{"method": "item/reasoning/summaryTextDelta", "params": map[string]any{"threadId": "foreign-thread", "turnId": "turn-1", "itemId": "reason", "summaryIndex": 0, "delta": "foreign-thread"}})
			for index, delta := range []string{"甲", "乙", "丙"} {
				summaryIndex := 0
				if index == 2 {
					summaryIndex = 1
				}
				_ = encoder.Encode(map[string]any{"method": "item/reasoning/summaryTextDelta", "params": map[string]any{"threadId": parameters.ThreadID, "turnId": "turn-1", "itemId": "reason", "summaryIndex": summaryIndex, "delta": delta}})
			}
			_ = encoder.Encode(map[string]any{"method": "item/reasoning/summaryTextDelta", "params": map[string]any{"threadId": parameters.ThreadID, "turnId": "foreign-turn", "itemId": "reason", "summaryIndex": 0, "delta": "foreign-turn"}})
			if string(mode) == "silent-turn" {
				continue
			}
			answer := `{"value":"last"}`
			switch string(mode) {
			case "invalid-json":
				answer = "{invalid"
			case "invalid-result":
				answer = `{"wrong":true}`
			case "long-result":
				answer = strings.Repeat("a", 100001)
			case "long-unicode":
				answer = strings.Repeat("😀", 50001)
			case "valid-unicode":
				answer = `{"value":"` + strings.Repeat("😀", 49990) + `"}`
			}
			if string(mode) != "no-answer" {
				for _, item := range []struct{ id, text string }{{"first", `{"value":"first"}`}, {"last", answer}, {"first", `{"value":"updated-first"}`}} {
					_ = encoder.Encode(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": parameters.ThreadID, "turnId": "turn-1", "item": map[string]string{"id": item.id, "type": "agentMessage", "text": item.text}}})
				}
			}
			status := "completed"
			if string(mode) == "failed" {
				status = "failed"
			}
			if string(mode) == "interrupted" {
				status = "interrupted"
			}
			_ = encoder.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": parameters.ThreadID, "turn": map[string]any{"id": "turn-1", "status": status, "error": map[string]string{"message": "synthetic private terminal detail"}}}})
			if string(mode) == "events-before-ack" {
				_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]any{"turn": map[string]string{"id": "turn-1"}}})
			}
		case "turn/interrupt", "thread/unsubscribe":
			_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]bool{"ok": true}})
		case "initialize":
			if string(mode) != "silent-initialize" {
				_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]bool{"ready": true}})
			}
		case "initialized":
		case "echo":
			_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]json.RawMessage{"echo": request.Params}})
		case "reverse":
			reverse = append(reverse, request)
			if len(reverse) == 2 {
				for index := 1; index >= 0; index-- {
					item := reverse[index]
					_ = encoder.Encode(map[string]any{"id": item.ID, "result": map[string]json.RawMessage{"echo": item.Params}})
				}
				reverse = nil
			}
		case "reject":
			_ = encoder.Encode(map[string]any{"id": request.ID, "error": map[string]string{"message": "synthetic private diagnostic"}})
		case "truthy":
			_ = encoder.Encode(map[string]any{"id": request.ID, "error": request.Params, "result": map[string]bool{"ok": true}})
		case "notify":
			_ = encoder.Encode(map[string]any{"id": 9999, "result": map[string]bool{"late": true}})
			_ = encoder.Encode(map[string]any{"method": "item/reasoning/summaryTextDelta", "params": map[string]any{"threadId": "thread-1", "turnId": "turn-1", "itemId": "item-1", "summaryIndex": 0, "delta": "公开摘要", "unused": "stripped"}})
			_ = encoder.Encode(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": "thread-1", "item": map[string]string{"id": "answer", "type": "agentMessage", "text": "{}"}}})
			_ = encoder.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "thread-1", "turn": map[string]any{"id": "turn-1", "status": "completed", "error": nil}, "tokenUsage": nil}})
			_ = encoder.Encode(map[string]any{"method": "item/invalid", "params": map[string]any{"threadId": nil}})
			_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]bool{"ok": true}})
		case "interactive":
			interactive = request.ID
			_ = encoder.Encode(map[string]any{"id": "approval-1", "method": "item/commandExecution/requestApproval", "params": map[string]string{"command": "not-executed"}})
			_ = encoder.Encode(map[string]any{"id": 9001, "method": "item/tool/call", "params": map[string]string{"tool": "not-executed"}})
		case "malformed":
			_, _ = fmt.Fprintln(os.Stdout, "not-json")
		case "bad-wrapper":
			_, _ = fmt.Fprintln(os.Stdout, `{"id":null}`)
		case "exit":
			return fixtureExit()
		case "silent":
			_ = encoder.Encode(map[string]any{"method": "fixture/waiting", "params": map[string]any{"itemId": string(request.ID)}})
		case "environment":
			keys := map[string]bool{}
			for _, item := range os.Environ() {
				keys[strings.SplitN(item, "=", 2)[0]] = true
			}
			cwd, _ := os.Getwd()
			_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]any{"keys": keys, "home": os.Getenv("CODEX_HOME"), "cwd": cwd, "args": os.Args[1:]}})
		}
	}
	// 只在显式故障模式模拟CLI无视SIGTERM和stdin关闭；由父客户端的一秒兜底回收。
	if string(mode) == "ignore-termination" {
		for {
			time.Sleep(time.Hour)
		}
	}
	return 0
}

// fixtureExit 仅对当前合成子进程注入真实崩溃，避免race运行时退出等待被误当作分析超时。
func fixtureExit() int {
	process, e := os.FindProcess(os.Getpid())
	if e == nil {
		_ = process.Kill()
	}
	return 0
}

// fixtureClient 为t创建专用合成home和当前测试ELF子进程；timeout为真实RPC等待上限，t退出时只回收自己的客户端。
func fixtureClient(t *testing.T, mode string, timeout time.Duration) (*Client, string) {
	t.Helper()
	home := t.TempDir()
	cwd := filepath.Join(home, "workspace")
	if e := os.Mkdir(cwd, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(home, "mode"), []byte(mode), 0600); e != nil {
		t.Fatal(e)
	}
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	client, e := New(Options{Executable: executable, Home: home, CWD: cwd, RPCTimeout: timeout})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(client.Close)
	return client, home
}

// TestClientHandshakeConcurrencyAndEnvironment 验证一次握手、反序响应匹配、固定启动参数和环境白名单，无真实模型。
func TestClientHandshakeConcurrencyAndEnvironment(t *testing.T) {
	t.Setenv("UNIMICH_PRIVATE_SENTINEL", "must-not-inherit")
	client, home := fixtureClient(t, "basic", time.Second)
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			if e := client.Connect(context.Background()); e != nil {
				t.Error(e)
			}
		})
	}
	group.Wait()
	starts, e := os.ReadFile(filepath.Join(home, "starts"))
	if e != nil || len(strings.Fields(string(starts))) != 1 {
		t.Fatal("multiple initialization processes")
	}
	for index := range 2 {
		group.Go(func() {
			params := json.RawMessage(fmt.Sprintf(`{"value":%d}`, index))
			raw, e := client.Request(context.Background(), "reverse", params)
			if e != nil {
				t.Error(e)
				return
			}
			var result struct {
				Echo json.RawMessage `json:"echo"`
			}
			if json.Unmarshal(raw, &result) != nil || string(result.Echo) != string(params) {
				t.Error("response matched wrong request")
			}
		})
	}
	group.Wait()
	raw, e := client.Request(context.Background(), "environment", json.RawMessage(`{}`))
	if e != nil {
		t.Fatal(e)
	}
	var environment struct {
		Keys      map[string]bool
		Home, CWD string
		Args      []string
	}
	if json.Unmarshal(raw, &environment) != nil || environment.Home != home || environment.CWD != filepath.Join(home, "workspace") || !reflect.DeepEqual(environment.Args, []string{"app-server", "--listen", "stdio://"}) {
		t.Fatal("launch contract differs")
	}
	allowed := map[string]bool{"CODEX_HOME": true, "PATH": true, "HOME": true, "USERPROFILE": true, "SystemRoot": true, "TMPDIR": true, "TEMP": true, "TMP": true}
	for key := range environment.Keys {
		if !allowed[key] {
			t.Fatalf("unexpected inherited environment name: %s", key)
		}
	}
	if environment.Keys["UNIMICH_PRIVATE_SENTINEL"] {
		t.Fatal("private environment inherited")
	}
}

// TestClientNotificationsAndInteractiveDenial 验证完整真实行协议、未知响应忽略、无效通知剔除和双类型反向RPC拒绝。
func TestClientNotificationsAndInteractiveDenial(t *testing.T) {
	client, home := fixtureClient(t, "basic", time.Second)
	if e := client.Connect(context.Background()); e != nil {
		t.Fatal(e)
	}
	var notifications []Notification
	unsubscribe, e := client.Subscribe(func(event Notification) { notifications = append(notifications, event) }, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer unsubscribe()
	if _, e = client.Request(context.Background(), "notify", json.RawMessage(`{}`)); e != nil {
		t.Fatal(e)
	}
	if len(notifications) != 3 || notifications[0].Params.Delta == nil || *notifications[0].Params.Delta != "公开摘要" || notifications[2].Params.Turn.Status != Completed {
		t.Fatal("notification schema/order differs")
	}
	if _, e = client.Request(context.Background(), "interactive", json.RawMessage(`{}`)); e != nil {
		t.Fatal(e)
	}
	client.Close()
	log, e := os.ReadFile(filepath.Join(home, "wire.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	denials := 0
	for _, line := range strings.Split(strings.TrimSpace(string(log)), "\n") {
		var value struct {
			Error *struct {
				Code    int
				Message string
			}
		}
		if json.Unmarshal([]byte(line), &value) != nil {
			t.Fatal("invalid sent frame")
		}
		if value.Error != nil {
			denials++
			if value.Error.Code != -32601 || value.Error.Message != "Interactive tools are disabled in Photo Copilot" {
				t.Fatal("interactive RPC was not denied")
			}
		}
	}
	if denials != 2 {
		t.Fatal("missing numeric or string ID denial")
	}
}

// TestClientErrorsTimeoutAndReconnect 验证协议拒绝不泄露正文、错误真值、断线、超时、主动关闭及后续重连。
func TestClientErrorsTimeoutAndReconnect(t *testing.T) {
	for _, method := range []string{"reject", "malformed", "bad-wrapper", "exit", "silent"} {
		t.Run(method, func(t *testing.T) {
			client, _ := fixtureClient(t, "basic", 250*time.Millisecond)
			if e := client.Connect(context.Background()); e != nil {
				t.Fatal(e)
			}
			_, e := client.Request(context.Background(), method, json.RawMessage(`{}`))
			if e == nil || strings.Contains(e.Error(), "synthetic private") {
				t.Fatal("failure missing or raw diagnostic leaked")
			}
			client.Close()
			if e = client.Connect(context.Background()); e != nil {
				t.Fatal(e)
			}
			if _, e = client.Request(context.Background(), "echo", json.RawMessage(`{"reconnected":true}`)); e != nil {
				t.Fatal(e)
			}
		})
	}
	client, _ := fixtureClient(t, "basic", time.Second)
	if e := client.Connect(context.Background()); e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{"null", "false", "0", "-0", "0.0", `""`} {
		if _, e := client.Request(context.Background(), "truthy", json.RawMessage(raw)); e != nil {
			t.Fatal("falsy error rejected successful response")
		}
	}
	for _, raw := range []string{"{}", "[]", "true", "1", `"error"`} {
		if _, e := client.Request(context.Background(), "truthy", json.RawMessage(raw)); !errors.Is(e, errRejected) {
			t.Fatal("truthy error did not reject")
		}
	}
}

// TestClientCancellationRejectsAllPending 由真实子进程确认两个请求均已接收后再取消，所有等待者有界结束且无退休进程遗留。
func TestClientCancellationRejectsAllPending(t *testing.T) {
	client, _ := fixtureClient(t, "basic", time.Second)
	if e := client.Connect(context.Background()); e != nil {
		t.Fatal(e)
	}
	waiting := make(chan struct{}, 2)
	unsubscribe, e := client.Subscribe(func(event Notification) {
		if event.Method == "fixture/waiting" {
			waiting <- struct{}{}
		}
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer unsubscribe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	results := make(chan error, 2)
	go func() { _, e := client.Request(ctx, "silent", json.RawMessage(`{}`)); results <- e }()
	go func() { _, e := client.Request(context.Background(), "silent", json.RawMessage(`{}`)); results <- e }()
	for range 2 {
		select {
		case <-waiting:
		case <-time.After(2 * time.Second):
			t.Fatal("request was not received by fixture")
		}
	}
	cancel()
	cancelled, disconnected := 0, 0
	for range 2 {
		select {
		case e := <-results:
			if errors.Is(e, context.Canceled) {
				cancelled++
			}
			if errors.Is(e, errDisconnected) {
				disconnected++
			}
		case <-time.After(2 * time.Second):
			t.Fatal("pending request retained")
		}
	}
	if cancelled != 1 || disconnected != 1 {
		t.Fatal("cancel did not reject all pending requests")
	}
	client.Close()
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.owned) != 0 {
		t.Fatal("owned process retained after Close")
	}
}

// TestClientTimeoutOptions 检查原30秒默认值、整数毫秒边界及初始化阶段真实截止，不启动个人CLI。
func TestClientTimeoutOptions(t *testing.T) {
	client, e := New(Options{})
	if e != nil || client.options.RPCTimeout != 30*time.Second {
		t.Fatal("default timeout differs")
	}
	for _, value := range []time.Duration{-time.Millisecond, time.Nanosecond, 300*time.Second + time.Millisecond} {
		if _, e = New(Options{RPCTimeout: value}); e == nil {
			t.Fatal("invalid timeout accepted")
		}
	}
	client, _ = fixtureClient(t, "silent-initialize", 100*time.Millisecond)
	if e = client.Connect(context.Background()); !errors.Is(e, errDisconnected) {
		t.Fatal("initialize timeout did not disconnect")
	}
}

// TestClientCloseReapsUnresponsiveProcess 验证先SIGTERM再一秒强制回收，只影响本实例持有的合成子进程。
func TestClientCloseReapsUnresponsiveProcess(t *testing.T) {
	client, _ := fixtureClient(t, "ignore-termination", time.Second)
	if e := client.Connect(context.Background()); e != nil {
		t.Fatal(e)
	}
	started := time.Now()
	closed := make(chan struct{})
	go func() { client.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("unresponsive owned process survived Close")
	}
	if time.Since(started) < 900*time.Millisecond {
		t.Fatal("fixture did not exercise forced termination fallback")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.owned) != 0 {
		t.Fatal("unresponsive process retained")
	}
}
