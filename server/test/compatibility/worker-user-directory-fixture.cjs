/** 冻结 StorageRepository.unlinkDir 的非 root 真实文件/权限参照；只写固定容器 tmpfs。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),crypto=require('node:crypto');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json'),{StorageRepository}=r('./dist/repositories/storage.repository.js'),{LoggingRepository}=r('./dist/repositories/logging.repository.js');
const root='/tmp/unimich-user-directory-fixture',id='20000000-0000-4000-8000-000000000001',leaf='library/'+id;
/** prepare 按 seeds 重建合成根；kind 仅支持 dir/file/link，不接收外部路径。 */
function prepare(seeds){fs.rmSync(root,{recursive:true,force:true});fs.mkdirSync(root);for(const seed of seeds){const full=path.join(root,seed.path);fs.mkdirSync(path.dirname(full),{recursive:true});if(seed.kind==='dir')fs.mkdirSync(full,{recursive:true});else if(seed.kind==='link')fs.symlinkSync(seed.target,full);else fs.writeFileSync(full,seed.content);}}
/** modes 为本场景明确路径应用权限或恢复读取权限；已删除路径忽略 ENOENT。 */
function modes(entries,restore){for(const entry of entries){try{fs.chmodSync(path.join(root,entry.path),restore?0o700:entry.mode);}catch(error){if(error.code!=='ENOENT')throw error;}}}
/** snapshot 只读本轮合成根，不跟随链接；返回有序目录、链接或文件内容摘要。 */
function snapshot(){const result=[];function visit(relative){for(const name of fs.readdirSync(path.join(root,relative)).sort()){const rel=path.posix.join(relative,name),full=path.join(root,rel),stat=fs.lstatSync(full);if(stat.isSymbolicLink())result.push({path:rel,link:fs.readlinkSync(full)});else if(stat.isDirectory()){result.push({path:rel,directory:true});visit(rel);}else result.push({path:rel,sha256:crypto.createHash('sha256').update(fs.readFileSync(full)).digest('hex')});}}visit('');return result;}
/** main 在 uid65534 的固定隔离目录执行两轮，权限恢复只用于独立快照与夹具清理。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_USER_DIRECTORY_TEST,'isolated');assert.equal(process.getuid(),65534);
 const definitions=[{name:'normal'},{name:'missing',missing:true},{name:'regular-file',file:true},{name:'leaf-link',link:'../../external'},{name:'broken-link',link:'../../absent'},{name:'locked-parent',modes:[{path:'library',mode:0}]},{name:'unreadable-directory',modes:[{path:leaf,mode:0}]},{name:'locked-child',single:true,modes:[{path:leaf+'/nested',mode:0}]},{name:'write-execute-parent',modes:[{path:'library',mode:0o300}]},{name:'unreadable-file',modes:[{path:leaf+'/file.txt',mode:0}]},{name:'not-directory-parent',parentFile:true},{name:'long-label',label:'a'.repeat(256),missing:true},{name:'loop-parent',parentLoop:true}],cases=[];
 const storage=new StorageRepository(new LoggingRepository(undefined,undefined));
 for(const fixture of definitions){
  const seeds=[{path:'keep.txt',kind:'file',content:'keep'},{path:'external/keep.txt',kind:'file',content:'external'}];
  if(fixture.parentFile)seeds.push({path:'library',kind:'file',content:'parent-file'});
  else if(fixture.parentLoop)seeds.push({path:'library',kind:'link',target:'library'});
  else{seeds.push({path:'library',kind:'dir'});if(!fixture.missing){if(fixture.link)seeds.push({path:leaf,kind:'link',target:fixture.link});else if(fixture.file)seeds.push({path:leaf,kind:'file',content:'plain-file'});else{seeds.push({path:leaf+'/nested/file.txt',kind:'file',content:'nested'});if(!fixture.single)seeds.push({path:leaf+'/file.txt',kind:'file',content:'top-file'},{path:leaf+'/empty',kind:'dir'},{path:leaf+'/external-link',kind:'link',target:'../../external'});}}}
  prepare(seeds);const steps=[];
  try{for(let repeat=0;repeat<2;repeat++){modes(fixture.modes||[],false);let error='';try{await storage.unlinkDir(path.join(root,'library',fixture.label||id),{recursive:true,force:true});}catch(cause){error=cause.message;}finally{modes(fixture.modes||[],true);}steps.push({error,files:snapshot()});}}
  finally{modes(fixture.modes||[],true);}
  cases.push({name:fixture.name,label:fixture.label||null,seeds,modes:fixture.modes||[],steps});
 }
 fs.writeFileSync('/tmp/worker-user-directory-original.json',JSON.stringify({kind:'original_worker_user_directory',root,id,cases}));fs.rmSync(root,{recursive:true,force:true});
 console.log(JSON.stringify({kind:'original_worker_user_directory',cases:cases.length,steps:cases.length*2,uid:process.getuid()}));
}
main().catch(error=>{console.error(error);process.exitCode=1;});
