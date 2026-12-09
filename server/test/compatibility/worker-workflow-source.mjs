/** 当前工作流服务及其实际静态依赖闭包覆盖；冻结镜像只提供Node/外部包/原core WASM，不替代当前源码。 */
import assert from'node:assert/strict';
import{createRequire}from'node:module';
import{mkdirSync,readFileSync,writeFileSync,existsSync}from'node:fs';
import{resolve,dirname,relative}from'node:path';
import{randomBytes,createHash}from'node:crypto';

/** prepareWorkerWorkflowSource 从明确的六个实际服务入口追踪转译后保留的src/相对导入，生成逐文件SHA清单。 */
export function prepareWorkerWorkflowSource(root,build){
 const ts=createRequire(resolve(root,'server/package.json'))('typescript'),sourceRoot=resolve(root,'server/src'),directory=resolve(build,'worker-workflow-source-'+randomBytes(6).toString('hex')),pending=['services/workflow-execution.service.ts','services/asset.service.ts','services/album.service.ts','services/tag.service.ts','services/metadata.service.ts','services/notification.service.ts'],visited=new Set(),manifest=[];
 while(pending.length){const file=pending.shift();if(visited.has(file))continue;visited.add(file);const input=resolve(sourceRoot,file);assert(input.startsWith(sourceRoot+'/'),'Workflow reference escaped source root');const source=readFileSync(input,'utf8'),result=ts.transpileModule(source,{fileName:file,compilerOptions:{target:ts.ScriptTarget.ES2024,module:ts.ModuleKind.ES2022,jsx:ts.JsxEmit.React,experimentalDecorators:true,emitDecoratorMetadata:true,esModuleInterop:true},reportDiagnostics:true});assert(!result.diagnostics?.some(d=>d.category===ts.DiagnosticCategory.Error),'Workflow reference transpilation failed: '+file);
  for(const match of result.outputText.matchAll(/(?:from\s*|import\s*\(\s*|import\s*)['"]([^'"]+)['"]/g)){const name=match[1];if(!name.startsWith('src/')&&!name.startsWith('.'))continue;const dependency=name.startsWith('src/')?name.slice(4):relative(sourceRoot,resolve(dirname(input),name));let candidate=dependency.replace(/\.js$/,'.ts');if(!existsSync(resolve(sourceRoot,candidate))&&existsSync(resolve(sourceRoot,candidate+'x')))candidate+='x';if(existsSync(resolve(sourceRoot,candidate)))pending.push(candidate)}
  const target=resolve(directory,file.replace(/\.tsx?$/,'.js'));mkdirSync(dirname(target),{recursive:true});writeFileSync(target,result.outputText.replace(/((?:from\s*|import\s*\(\s*|import\s*)['"])src\/([^'"]+)/g,(_,prefix,module)=>prefix+relative(dirname(file),module).replace(/^(?!\.)/,'./')));manifest.push({source:'server/src/'+file,sha256:createHash('sha256').update(source).digest('hex')});
 }
 manifest.sort((a,b)=>a.source.localeCompare(b.source));return{directory,manifest};
}
