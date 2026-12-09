/** 仅为隔离验证编译当前完整迁移，不修改历史源文件或生产镜像。 */
import assert from 'node:assert/strict';
import {randomBytes,createHash}from'node:crypto';
import {mkdirSync,readdirSync,readFileSync,writeFileSync}from'node:fs';
import {resolve,relative}from'node:path';
import {createRequire}from'node:module';

/** prepareWorkerMigrations 将 root 的全部原迁移编译到 build 下唯一目录，返回目录、清单路径及源码摘要。 */
export function prepareWorkerMigrations(root,build){
 const require=createRequire(resolve(root,'server/package.json')),ts=require('typescript'),directory=resolve(build,'worker-current-migrations-'+randomBytes(6).toString('hex'));
 mkdirSync(directory,{recursive:true});const manifest=[];
 for(const file of readdirSync(resolve(root,'server/src/schema/migrations')).filter(name=>name.endsWith('.ts')).sort()){
  const source=readFileSync(resolve(root,'server/src/schema/migrations',file),'utf8');
  const result=ts.transpileModule(source,{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ES2022},reportDiagnostics:true});
  assert(!result.diagnostics?.some(item=>item.category===ts.DiagnosticCategory.Error),'Migration transpilation failed: '+file);
  // 与既有 tsc-alias 输出同样解析 src/；不转换 SQL 正文、原名或源内容。
  writeFileSync(resolve(directory,file.slice(0,-3)+'.js'),result.outputText.replace(/(from\s+['"])src\//g,'$1../../'));
  manifest.push({name:file.slice(0,-3),source:relative(root,resolve(root,'server/src/schema/migrations',file)),sha256:createHash('sha256').update(source).digest('hex')});
 }
 const manifestFile=resolve(directory,'../'+directory.split('/').at(-1)+'.json');writeFileSync(manifestFile,JSON.stringify(manifest));return{directory,manifestFile,manifest};
}
