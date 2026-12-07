/** 从已核验隔离 worker 提取 PostgreSQL 14–18 客户端、动态库及版权文件到仓库外构建目录；不导出环境或图库。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {readFileSync,mkdirSync,writeFileSync,existsSync} from 'node:fs';
import {resolve,dirname} from 'node:path';
import {createHash} from 'node:crypto';
import {fileURLToPath} from 'node:url';
const [statePath,outputPath]=process.argv.slice(2);assert(statePath?.startsWith('/')&&outputPath?.startsWith('/'));
const state=resolve(statePath),output=resolve(outputPath),repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');assert(!output.startsWith(repository+'/'));
const identity=JSON.parse(readFileSync(resolve(state,'identity.json'),'utf8'));assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
const source=identity.project+'-worker-1';const inspection=JSON.parse(execFileSync('docker',['inspect',source],{encoding:'utf8'}))[0];assert.equal(inspection.Image,identity.worker);assert.equal(inspection.Config.Labels['com.docker.compose.project'],identity.project);assert(inspection.State.Running);
const paths=new Set(),packages=new Set(['postgresql-client-common']);
/** command 以固定二进制/参数在已核验 worker 执行只读命令，返回文本；调用方不得传 shell 或凭据。 */
function command(...args){return execFileSync('docker',['exec',source,...args],{encoding:'utf8'}).trim();}
for(const major of [14,15,16,17,18])for(const bin of ['pg_dump','psql']){const path=`/usr/lib/postgresql/${major}/bin/${bin}`;paths.add(path);packages.add('postgresql-client-'+major);const linked=command('ldd',path);assert(!linked.includes('not found'));for(const match of linked.matchAll(/(?:=>\s+|^\s*)(\/[^\s]+)\s+\(/gm))paths.add(match[1]);}
for(const path of [...paths]){const canonical=command('readlink','-f',path);for(const alternative of [path,canonical]){try{const result=command('dpkg-query','-S',alternative);for(const line of result.split('\n')){const match=line.match(/^([^\s]+): \/.*$/);if(match)for(const name of match[1].split(', '))packages.add(name.split(':')[0]);}}catch{/* merged-/usr 的别名不一定单独记录；canonical 路径仍参与查询。 */}}}
for(const name of packages){const path='/usr/share/doc/'+name+'/copyright';if(command('test','-f',path)==='')paths.add(path);}
mkdirSync(output,{recursive:true});const manifest=[];
for(const path of [...paths].sort()){assert(/^\/(lib|lib64|usr\/lib|usr\/share\/doc)\//.test(path));const destination=resolve(output,'.'+path);assert(destination.startsWith(output+'/'));assert(!existsSync(destination),'Use a fresh runtime output directory');mkdirSync(dirname(destination),{recursive:true});execFileSync('docker',['cp','-L',source+':'+path,destination]);const data=readFileSync(destination);manifest.push({path,bytes:data.length,sha256:createHash('sha256').update(data).digest('hex')});}
// 层内只记录内容，来源镜像凭据保存在层外，避免 worker 无关重建使工具层失效。
const record={postgresVersions:[14,15,16,17,18],containsNode:false,files:manifest};
const content=JSON.stringify(record,null,2)+'\n';
writeFileSync(resolve(output,'postgres-runtime-manifest.json'),content);
const receipt={sourceImage:inspection.Image,manifestSHA256:createHash('sha256').update(content).digest('hex'),files:manifest.length,bytes:manifest.reduce((sum,file)=>sum+file.bytes,0),output};
writeFileSync(output+'.source.json',JSON.stringify(receipt,null,2)+'\n');
console.log(JSON.stringify(receipt));
