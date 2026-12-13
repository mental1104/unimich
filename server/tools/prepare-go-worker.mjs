import {prepareExiv2} from './prepare-exiv2.mjs';
/** 从公开工具上下文与不可变worker镜像准备Go运行层，不读取运行容器或图库。
 * 参数为镜像sha256、工具目录、原生像素工具、排序工具、全新外部输出目录，全部路径须绝对。
 */
import fs from 'node:fs';
import path from 'node:path';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
const [source,tools,native,unicode,output]=process.argv.slice(2);
assert.match(source||'',/^sha256:[a-f0-9]{64}$/);for(const v of [tools,native,unicode,output])assert(path.isAbsolute(v||''));assert(!fs.existsSync(output),'Fresh output required');
const root=path.resolve(import.meta.dirname,'../..');assert(!output.startsWith(root+'/'),'External output required');
// worker的中间像素协议必须匹配当前Go适配器；旧头像/早期worker工件不具备此帧标识，禁止混装。
assert(fs.readFileSync(native).includes(Buffer.from('UMICRAW1')),'Current worker raw-pixel protocol required; rebuild native image tool');
assert.equal(JSON.parse(execFileSync('docker',['image','inspect',source]))[0].Id,source);
fs.mkdirSync(output,{recursive:true,mode:0o700});fs.chmodSync(output,0o700);
const layers=['postgres-runtime','compression-runtime','profile-image-runtime','panorama-runtime','search-unicode-runtime','photo-edit-metadata-runtime','photo-edit-image-runtime','restic-runtime','restic-proxy-runtime','identity','certs','notices','build-versions'];
for(const layer of layers)fs.cpSync(path.join(tools,layer),path.join(output,layer),{recursive:true,verbatimSymlinks:true});
const imageBinary=path.join(output,'profile-image-runtime/usr/local/bin/unimich-profile-image');fs.unlinkSync(imageBinary);fs.copyFileSync(native,imageBinary);
const unicodeTarget=path.join(output,'search-unicode-runtime/usr/local/bin/unimich-search-unicode');fs.unlinkSync(unicodeTarget);fs.copyFileSync(unicode,unicodeTarget);
const name='unimich-worker-tools-'+randomBytes(6).toString('hex');
/** cp 仅读取固定公开资源到dest；容器不启动、不挂载业务目录。 */
function cp(from,dest){execFileSync('docker',['cp',name+':'+from,dest],{stdio:'pipe'});}
try {
 execFileSync('docker',['create','--name',name,'--network','none','--entrypoint','node',source]);
 cp('/build/geodata',output+'/geodata');cp('/build/plugins',output+'/plugins');fs.mkdirSync(output+'/geotz');
 // 固定辅助工具及实际ELF依赖来自同一冻结镜像；不安装包、不复制Node或原应用。
 const dependencies=execFileSync('docker',['run','--rm','--network','none','--read-only','--entrypoint','/bin/sh',source,'-c','ldd /usr/bin/cp /usr/bin/nice /usr/bin/env'],{encoding:'utf8'});
 const utilities=new Set(['/usr/bin/cp','/usr/bin/nice','/usr/bin/env','/usr/share/doc/coreutils/copyright',...dependencies.matchAll(/(?:=>\s+|^\s*)(\/[^\s]+)/gm)].map(item=>typeof item==='string'?item:item[1].replace(/:$/,'')));
 for(const file of utilities){const destination=path.join(output,'worker-system-runtime',file);fs.mkdirSync(path.dirname(destination),{recursive:true});execFileSync('docker',['cp','-L',name+':'+file,destination],{stdio:'pipe'});}
 const temporary=output+'/geo-source';cp('/usr/src/app/server/node_modules/geo-tz',temporary);
 if(fs.lstatSync(temporary).isSymbolicLink()){
  const target=path.posix.resolve('/usr/src/app/server/node_modules',fs.readlinkSync(temporary));fs.unlinkSync(temporary);cp(target,temporary);
 }
 for(const file of ['timezones-1970.geojson.index.json','timezones-1970.geojson.geo.dat'])fs.copyFileSync(temporary+'/data/'+file,output+'/geotz/'+file);
 fs.rmSync(temporary,{recursive:true});
} finally {execFileSync('docker',['rm','--volumes',name],{stdio:'pipe'});}
fs.copyFileSync(root+'/build/unimich-worker',output+'/binary');fs.copyFileSync(root+'/server/Dockerfile.worker',output+'/Dockerfile');
/** modes 规范本轮输出的文件权限，符号链接保持原目标；不访问外部文件。 */
function modes(p){const s=fs.lstatSync(p);if(s.isSymbolicLink())return;if(s.isDirectory()){fs.chmodSync(p,0o755);for(const n of fs.readdirSync(p))modes(path.join(p,n));}else{fs.chmodSync(p,(s.mode&0o111)?0o755:0o644);}}
prepareExiv2(output+'/worker-system-runtime');
modes(output);fs.chmodSync(output,0o700);for(const p of ['binary','profile-image-runtime/usr/local/bin/unimich-profile-image'])fs.chmodSync(output+'/'+p,0o755);
const receipt={sourceImage:source,unicodeSHA256:createHash('sha256').update(fs.readFileSync(unicode)).digest('hex'),nativeImageSHA256:createHash('sha256').update(fs.readFileSync(native)).digest('hex'),workerSHA256:createHash('sha256').update(fs.readFileSync(output+'/binary')).digest('hex'),typescriptServiceIncluded:false};
fs.writeFileSync(output+'/SOURCE.json',JSON.stringify(receipt,null,2));console.log(JSON.stringify(receipt));
