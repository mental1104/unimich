package versioncheck

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"sync"

	"github.com/dop251/goja"
)

//go:embed vendor/modules.json
var ruleModules string

// Rules 复用既有纯 Go ECMAScript 引擎执行冻结 node-semver 的纯规则，不依赖 Node 进程或自有 TS 业务。
// 固定包模块不具备文件/网络/宿主 require 能力；实例串行，版本输入仅作为 JSON 数据传入。
type Rules struct {
	mutex     sync.Mutex
	vm        *goja.Runtime
	available goja.Callable
}

// NewRules 只加载明确冻结的 intersects 依赖闭包；不接受用户脚本或外部模块，失败不静默替换算法。
func NewRules() (*Rules, error) {
	vm := goja.New()
	script := `(function(){var sources=` + ruleModules + `,cache={},process={env:{},version:'v24.22.1'};function load(id){if(cache[id])return cache[id].exports;if(!Object.prototype.hasOwnProperty.call(sources,id))throw Error('Unknown fixed version rule module');var module={exports:{}};cache[id]=module;var prefix=id.slice(0,id.lastIndexOf('/')+1);function fixedRequire(name){if(name.charAt(0)!=='.')throw Error('Unsupported version rule dependency');var parts=(prefix+name).split('/'),clean=[];for(var i=0;i<parts.length;i++){if(parts[i]==='.'||parts[i]==='')continue;if(parts[i]==='..')clean.pop();else clean.push(parts[i]);}var path='./'+clean.join('/');if(!path.endsWith('.js'))path+='.js';return load(path);}new Function('module','exports','require','process',sources[id])(module,module.exports,fixedRequire,process);return module.exports;}var intersects=load('./ranges/intersects.js');return function(raw,channel,history){if(history){var SemVer=load('./classes/semver.js');return new SemVer(JSON.parse(raw)).compare('1.129.0')<0;}return intersects('>3.4.2',JSON.parse(raw),{includePrerelease:channel==='releaseCandidate'});};})()`
	value, err := vm.RunString(script)
	if err != nil {
		return nil, err
	}
	function, ok := goja.AssertFunction(value)
	if !ok {
		return nil, errors.New("version rule entry missing")
	}
	return &Rules{vm: vm, available: function}, nil
}

// WorkerReleaseAvailable 在 ctx 下保持原 intersects 及候选版本选项；元数据缺失/无效类型也交原规则拒绝。
// 取消中断纯规则执行，等回调完成后清除中断再释放实例，不给 JS 暴露宿主能力。
func (r *Rules) WorkerReleaseAvailable(ctx context.Context, channel string, version json.RawMessage) (bool, error) {
	return r.runRule(ctx, channel, version, false)
}

// WorkerVersionNeedsMemories 在 ctx 下严格解析 previous，并按原 SemVer 比较是否早于 1.129.0。
// 非法历史版本在写入新记录前报错，返回原 Error.message，不执行不可信脚本。
func (r *Rules) WorkerVersionNeedsMemories(ctx context.Context, previous string) (bool, error) {
	raw, err := json.Marshal(previous)
	if err != nil {
		return false, err
	}
	return r.runRule(ctx, "", raw, true)
}

// runRule 串行执行固定规则；channel/version 用于发布比较，history 切换为历史阈值判断。
// ctx 取消中断 VM，返回前清除中断；历史解析错误只暴露原 message。
func (r *Rules) runRule(ctx context.Context, channel string, version json.RawMessage, history bool) (bool, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { r.vm.Interrupt("cancelled"); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
		r.vm.ClearInterrupt()
	}()
	raw := string(version)
	if raw == "" {
		raw = "null"
	}
	value, err := r.available(goja.Undefined(), r.vm.ToValue(raw), r.vm.ToValue(channel), r.vm.ToValue(history))
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		if history {
			var exception *goja.Exception
			if errors.As(err, &exception) {
				return false, errors.New(exception.Value().ToObject(r.vm).Get("message").String())
			}
		}
		return false, err
	}
	return value.ToBoolean(), nil
}
