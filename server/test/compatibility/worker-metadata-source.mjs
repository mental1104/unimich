/** 隔离元数据差分使用当前源码及其静态本地依赖；旧镜像仅提供冻结的第三方依赖与工具。 */
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {resolve,dirname,relative} from 'node:path';
import {randomBytes,createHash} from 'node:crypto';

/** prepareWorkerMetadataSource 从真实元数据入口和完整事件注册表追踪 src 导入。
 * root 是仓库绝对路径，build 是仅供测试的产物目录；不修改原源码或镜像。
 * 返回转译目录和每份原文件的 SHA256；缺失依赖或转译错误立即失败，调用方只覆盖自有测试容器。
 */
export function prepareWorkerMetadataSource(root,build){
 const ts=createRequire(resolve(root,'server/package.json'))('typescript');
 const directory=resolve(build,'worker-metadata-source-'+randomBytes(6).toString('hex'));
 const pending=['services/metadata.service.ts','services/index.ts'],seen=new Set(),manifest=[];
 while(pending.length){
  const file=pending.pop();if(seen.has(file))continue;seen.add(file);
  const source=readFileSync(resolve(root,'server/src',file),'utf8');
  // 追踪原文件的导入，而非仅追踪转译后保留的符号，确保装饰器和事件注册也来自当前版本。
  for(const match of source.matchAll(/(?:from\s*|import\s*\(\s*|import\s*)['"]src\/([^'"]+)['"]/g)){
   let dependency=match[1].replace(/\.js$/,'.ts');
   if(!existsSync(resolve(root,'server/src',dependency))&&existsSync(resolve(root,'server/src',dependency+'x')))dependency+='x';
   assert(existsSync(resolve(root,'server/src',dependency)),'Missing current metadata dependency: '+dependency);
   pending.push(dependency);
  }
  const output=ts.transpileModule(source,{fileName:file,compilerOptions:{target:ts.ScriptTarget.ES2024,module:ts.ModuleKind.ES2022,jsx:ts.JsxEmit.React,experimentalDecorators:true,emitDecoratorMetadata:true,esModuleInterop:true},reportDiagnostics:true});
  assert(!output.diagnostics?.some(d=>d.category===ts.DiagnosticCategory.Error),'Metadata reference transpilation failed: '+file);
  const target=resolve(directory,file.replace(/\.tsx?$/,'.js'));mkdirSync(dirname(target),{recursive:true});
  writeFileSync(target,output.outputText.replace(/((?:from\s*|import\s*\(\s*|import\s*)['"])src\/([^'"]+)/g,(_,prefix,module)=>prefix+relative(dirname(file),module).replace(/^(?!\.)/,'./')));
  manifest.push({source:'server/src/'+file,sha256:createHash('sha256').update(source).digest('hex')});
 }
 manifest.sort((a,b)=>a.source.localeCompare(b.source));
 return {directory,manifest};
}
