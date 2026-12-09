/** 从明确冻结 worker 提取 node-semver 的纯规则依赖闭包和版权；不打包 Node 或自有 TypeScript 服务。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
const image='sha256:253a55c778013c7aaf16ad84415b6d4d4286cbef677679e7fc59bf2597ec2273';
const destination=resolve(dirname(fileURLToPath(import.meta.url)),'../internal/adapters/versioncheck/vendor');
const script=String.raw`const fs=require('fs'),path=require('path'),r=require('module').createRequire('/usr/src/app/server/package.json');const base=path.dirname(r.resolve('semver/package.json')),sources={};
/** collect 只允许固定包内相对模块；完整保留原始第三方字节，发现 Node 内建依赖直接失败。 */
function collect(id){if(sources[id])return;const text=fs.readFileSync(path.join(base,id),'utf8');sources[id]=text;for(const match of text.matchAll(/require\(['"]([^'"]+)['"]\)/g)){if(!match[1].startsWith('.'))throw Error('Unexpected non-relative semver dependency');let next='./'+path.posix.normalize(path.posix.join(path.posix.dirname(id),match[1]));if(!next.endsWith('.js'))next+='.js';if(next.includes('../'))throw Error('Unexpected semver dependency escape');collect(next);}}
collect('./ranges/intersects.js');process.stdout.write(JSON.stringify({sources,license:fs.readFileSync(path.join(base,'LICENSE'),'utf8'),version:r('semver/package.json').version,node:process.version}));`;
const extracted=JSON.parse(execFileSync('docker',['run','--rm','--network','none','--entrypoint','node',image,'-e',script],{encoding:'utf8',maxBuffer:2*1024*1024}));
assert(extracted.sources['./ranges/intersects.js']);assert(Object.keys(extracted.sources).length>1,'Semver dependency closure missing');
mkdirSync(destination,{recursive:true});writeFileSync(resolve(destination,'modules.json'),JSON.stringify(extracted.sources,null,2)+'\n');writeFileSync(resolve(destination,'LICENSE.semver'),extracted.license);
const source={image,node:extracted.node,package:'semver',version:extracted.version,entry:'./ranges/intersects.js',hostCapabilities:false,files:Object.fromEntries(Object.entries(extracted.sources).map(([name,text])=>[name,createHash('sha256').update(text).digest('hex')]))};writeFileSync(resolve(destination,'SOURCE.json'),JSON.stringify(source,null,2)+'\n');console.log(JSON.stringify({kind:'worker_semver_fixed_rules',modules:Object.keys(source.files).length,version:source.version,node:source.node}));
// 后续镜像通知层使用同一份许可和来源字节，避免重新提取规则时只更新嵌入文件而遗漏分发声明。
const notices=resolve(dirname(fileURLToPath(import.meta.url)),'../runtime/notices/semver');mkdirSync(notices,{recursive:true});writeFileSync(resolve(notices,'LICENSE'),extracted.license);writeFileSync(resolve(notices,'SOURCE.json'),JSON.stringify(source,null,2)+'\n');
