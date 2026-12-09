package globmatch

import (
	"context"
	_ "embed"
	"errors"
	"github.com/dop251/goja"
	"sync"
)

//go:embed vendor/modules.json
var modules string

// Matcher 复用已有纯Go ECMAScript引擎执行冻结第三方picomatch规则，与UA解析器相同；无文件/网络/Node能力。
type Matcher struct {
	mu    sync.Mutex
	vm    *goja.Runtime
	match goja.Callable
}

// New 只装入固定第三方模块并提供Linux字符串路径规则；不启动Node、不加载自有TS业务或外部脚本。
func New() (*Matcher, error) {
	vm := goja.New()
	script := `(function(){var sources=` + modules + `,cache={},process={platform:'linux',version:'v24.22.1'};function load(id){if(cache[id])return cache[id].exports;if(!Object.prototype.hasOwnProperty.call(sources,id))throw Error('Unknown fixed glob module');var module={exports:{}};cache[id]=module;var prefix=id.slice(0,id.lastIndexOf('/')+1);function fixedRequire(name){if(name==='path'||name==='node:path')return{sep:'/',basename:function(path){return path.replace(/\/+$/,'').split('/').pop();}};var parts=(prefix+name).split('/'),clean=[];for(var i=0;i<parts.length;i++){if(parts[i]==='.'||parts[i]==='')continue;if(parts[i]==='..')clean.pop();else clean.push(parts[i]);}var path='./'+clean.join('/');if(!path.endsWith('.js'))path+='.js';return load(path);}new Function('module','exports','require','process',sources[id])(module,module.exports,fixedRequire,process);return module.exports;}var match=load('./index.js');return function(path,pattern){return match.isMatch(path,pattern,{nocase:true});};})()`
	value, err := vm.RunString(script)
	if err != nil {
		return nil, err
	}
	fn, ok := goja.AssertFunction(value)
	if !ok {
		return nil, errors.New("Glob matcher entry missing")
	}
	return &Matcher{vm: vm, match: fn}, nil
}

// Match 在ctx下判断path是否符合pattern，保留原nocase/dot/brace/extglob语义；调用串行且取消会中断执行。
func (m *Matcher) Match(ctx context.Context, path, pattern string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { m.vm.Interrupt("cancelled"); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
		m.vm.ClearInterrupt()
	}()
	value, err := m.match(goja.Undefined(), m.vm.ToValue(path), m.vm.ToValue(pattern))
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, err
	}
	return value.ToBoolean(), nil
}
