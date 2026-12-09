package globmatch

import (
	"context"
	"errors"
	"github.com/dop251/goja"
	"github.com/mental1104/immich/server/internal/ports"
	"sync"
)

// WorkerLibraryMatcher 借用同一冻结picomatch模块集合，只增加原目录监听dot:true选项；无Node、文件或网络能力。
// VM调用串行，最多缓存32组已编译规则，避免全库逐文件重复解析或长期保存无限配置历史。
type WorkerLibraryMatcher struct {
	mutex sync.Mutex
	vm    *goja.Runtime
	match goja.Callable
}

// NewWorkerLibraryMatcher 装载固定第三方库和Linux路径原语；构造不读取媒体、不运行自有TS业务或外部脚本。
func NewWorkerLibraryMatcher() (*WorkerLibraryMatcher, error) {
	vm := goja.New()
	script := `(function(){var sources=` + modules + `,cache={},process={platform:'linux',version:'v24.22.1'};
 function load(id){if(cache[id])return cache[id].exports;if(!Object.prototype.hasOwnProperty.call(sources,id))throw Error('Unknown fixed glob module');var module={exports:{}};cache[id]=module;var prefix=id.slice(0,id.lastIndexOf('/')+1);
 function fixedRequire(name){if(name==='path'||name==='node:path')return{sep:'/',basename:function(path){return path.replace(/\/+$/,'').split('/').pop();}};var parts=(prefix+name).split('/'),clean=[];for(var i=0;i<parts.length;i++){if(parts[i]==='.'||parts[i]==='')continue;if(parts[i]==='..')clean.pop();else clean.push(parts[i]);}var path='./'+clean.join('/');if(!path.endsWith('.js'))path+='.js';return load(path);}
 new Function('module','exports','require','process',sources[id])(module,module.exports,fixedRequire,process);return module.exports;}
 var picomatch=load('./index.js'),compiled=new Map();return function(path,patterns,dot){var key=JSON.stringify([patterns,dot]),matcher=compiled.get(key);if(!matcher){matcher=picomatch(patterns,{nocase:true,dot:dot});if(compiled.size>=32)compiled.delete(compiled.keys().next().value);compiled.set(key,matcher);}return matcher(path);};})()`
	value, err := vm.RunString(script)
	if err != nil {
		return nil, err
	}
	call, ok := goja.AssertFunction(value)
	if !ok {
		return nil, errors.New("worker library glob entry missing")
	}
	return &WorkerLibraryMatcher{vm: vm, match: call}, nil
}

// MatchWorkerLibrary 在ctx取消/超时下判断path是否命中patterns，dot只由原调用路径决定；空规则返回false。
// path/patterns只读借用，不转交宿主解释器；调用结束清除中断，后续任务可复用同一VM。
func (m *WorkerLibraryMatcher) MatchWorkerLibrary(ctx context.Context, path string, patterns []string, dot bool) (bool, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(patterns) == 0 {
		return false, nil
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { m.vm.Interrupt("cancelled"); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
		m.vm.ClearInterrupt()
	}()
	result, err := m.match(goja.Undefined(), m.vm.ToValue(path), m.vm.ToValue(patterns), m.vm.ToValue(dot))
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, err
	}
	return result.ToBoolean(), nil
}

var _ ports.WorkerLibraryMatcher = (*WorkerLibraryMatcher)(nil)
