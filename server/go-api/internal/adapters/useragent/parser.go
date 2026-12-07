package useragent

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"github.com/dop251/goja"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"sync"
)

// source 保留冻结第三方库完整字节和版权；不包含自有TypeScript业务代码或Node兼容层。
//
//go:embed vendor/ua-parser.js
var source string

// Parser 拥有无宿主能力的固定UA解析器；mu串行化实例，JS只接收User-Agent字符串，不提供文件/网络/require。
type Parser struct {
	mu    sync.Mutex
	vm    *goja.Runtime
	parse goja.Callable
}

// New 编译固定第三方规则并保留原Node环境的模块入口；启动失败不静默改用另一套解析规则。
func New() (*Parser, error) {
	vm := goja.New()
	script := "(function(){var module={exports:{}};var exports=module.exports;\n" + source + "\nvar parse=module.exports.UAParser||module.exports;return function(ua){var value=parse(ua);return JSON.stringify({browser:value.browser.name,browserVersion:value.browser.version,os:value.os.name,osVersion:value.os.version});};})()"
	v, e := vm.RunString(script)
	if e != nil {
		return nil, errors.New("browser parser initialization failed")
	}
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return nil, errors.New("browser parser entry missing")
	}
	return &Parser{vm: vm, parse: fn}, nil
}

// Parse 在ctx下返回原四个允许字段；取消中断固定库执行，等待回调结束后清除中断再释放实例。
func (p *Parser) Parse(ctx context.Context, ua string) (domain.BrowserAgent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return domain.BrowserAgent{}, e
	}
	finished := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { p.vm.Interrupt("cancelled"); close(finished) })
	defer func() {
		if !stop() {
			<-finished
		}
		p.vm.ClearInterrupt()
	}()
	value, e := p.parse(goja.Undefined(), p.vm.ToValue(ua))
	if e != nil {
		if ctx.Err() != nil {
			return domain.BrowserAgent{}, ctx.Err()
		}
		return domain.BrowserAgent{}, errors.New("browser parsing failed")
	}
	var out domain.BrowserAgent
	e = json.Unmarshal([]byte(value.String()), &out)
	return out, e
}
