/** 原 StorageService/StorageRepository 的真实文件差分，只在独立容器的固定临时根及合成外部库写入。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),crypto=require('node:crypto');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {StorageService}=r('./dist/services/storage.service.js'),{StorageRepository}=r('./dist/repositories/storage.repository.js'),{LoggingRepository}=r('./dist/repositories/logging.repository.js');
const root='/tmp/unimich-file-delete-fixture',external='/tmp/unimich-file-delete-external',p=name=>root+'/'+name;
/** restore 为清理合成目录恢复访问权限；不改变待比较状态，且只使用固定种子中的目录。 */
function restore(seeds){for(const seed of seeds)if(seed.kind==='directory')try{fs.chmodSync(seed.path,0o700);}catch{}}
/** snapshot 通过显式种子回读文件内容、目录/链接和权限，不扫描未知目录；EACCES 显式记录。 */
function snapshot(seeds){return seeds.map(seed=>{try{const info=fs.lstatSync(seed.path),value={path:seed.path,kind:info.isSymbolicLink()?'symlink':info.isDirectory()?'directory':'file',mode:info.mode&0o777};if(value.kind==='file')value.sha256=crypto.createHash('sha256').update(fs.readFileSync(seed.path)).digest('hex');if(value.kind==='symlink')value.link=fs.readlinkSync(seed.path);return value;}catch(error){return{path:seed.path,kind:error.code==='ENOENT'?'missing':'error',error:error.code};}});}
/** main 在非 root 用户和无宿主挂载的测试容器创建/删除两轮，保留失败继续和内核路径语义。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_FILE_DELETE_TEST,'isolated');assert.notEqual(process.getuid(),0,'Non-root fixture required for real permission errors');
 const base=[{path:p('one.txt'),kind:'file',content:'one'},{path:p('two.txt'),kind:'file',content:'two'},{path:p('keep.txt'),kind:'file',content:'guard'},{path:external+'/keep.txt',kind:'file',content:'external guard'}];
 const definitions=[
  {name:'normal',files:[p('one.txt'),'two.txt']},
  {name:'empty',files:[]},
  {name:'falsy',files:[null,false,0,'',p('one.txt')]},
  {name:'invalid-items',files:[true,42,{},[],['one.txt'],p('one.txt')]},
  {name:'missing',files:[p('absent'),p('one.txt')]},
  {name:'missing-parent',files:[p('absent/child'),p('one.txt')]},
  {name:'duplicate',files:[p('one.txt'),p('one.txt'),p('two.txt')]},
  {name:'directory',files:[p('empty-dir'),p('one.txt')],extra:[{path:p('empty-dir'),kind:'directory'}]},
  {name:'nonempty-directory',files:[p('full-dir'),p('one.txt')],extra:[{path:p('full-dir'),kind:'directory'},{path:p('full-dir/child'),kind:'file',content:'keep child'}]},
  {name:'leaf-symlink',files:[p('leaf')],extra:[{path:p('leaf'),kind:'symlink',link:external+'/keep.txt'}]},
  {name:'broken-symlink',files:[p('leaf')],extra:[{path:p('leaf'),kind:'symlink',link:external+'/missing'}]},
  {name:'parent-symlink',files:[p('linked/library.jpg')],extra:[{path:external+'/library.jpg',kind:'file',content:'library original'},{path:p('linked'),kind:'symlink',link:external}]},
  {name:'kernel-dotdot',files:['linked/../victim'],extra:[{path:p('victim'),kind:'file',content:'keep local victim'},{path:external+'/sub',kind:'directory'},{path:external+'/victim',kind:'file',content:'delete external victim'},{path:p('linked'),kind:'symlink',link:external+'/sub'}]},
  {name:'not-directory',files:[p('one.txt/child'),p('two.txt')]},
  {name:'name-too-long',files:[p('x'.repeat(256)),p('one.txt')]},
  {name:'nul-path',files:['a\0b',p('one.txt')]},
  {name:'no-parent-permission',files:[p('blocked/child'),p('one.txt')],extra:[{path:p('blocked'),kind:'directory',mode:0},{path:p('blocked/child'),kind:'file',content:'keep blocked'}]},
  {name:'execute-write-parent',files:[p('write-only/child')],extra:[{path:p('write-only'),kind:'directory',mode:0o300},{path:p('write-only/child'),kind:'file',content:'delete with execute/write'}]},
  {name:'file-read-denied',files:[p('unreadable')],extra:[{path:p('unreadable'),kind:'file',content:'delete unreadable',mode:0}]},
  {name:'unicode-array',files:[p('相册/照片.jpg')],extra:[{path:p('相册/照片.jpg'),kind:'file',content:'unicode original'}]},
  {name:'string-iterable',files:'ab',extra:[{path:p('a'),kind:'file',content:'a'},{path:p('b'),kind:'file',content:'b'}]},
  {name:'unicode-iterable',files:'中😀',extra:[{path:p('中'),kind:'file',content:'zh'},{path:p('😀'),kind:'file',content:'emoji'}]},
  {name:'missing-field',omit:true},
  {name:'null-field',files:null},
  {name:'object-field',files:{}},
 ];
 const cases=[];let lastSeeds=[];
 try{for(const fixture of definitions){
  restore(lastSeeds);process.chdir('/tmp');fs.rmSync(root,{force:true,recursive:true});fs.rmSync(external,{force:true,recursive:true});fs.mkdirSync(root,{recursive:true});fs.mkdirSync(external,{recursive:true});
  const seeds=[...base,...fixture.extra||[]];lastSeeds=seeds;
  for(const seed of seeds)if(seed.kind==='directory')fs.mkdirSync(seed.path,{recursive:true,mode:0o700});
  for(const seed of seeds)if(seed.kind==='file'){fs.mkdirSync(path.dirname(seed.path),{recursive:true});fs.writeFileSync(seed.path,seed.content,{mode:0o600});}
  for(const seed of seeds)if(seed.kind==='symlink')fs.symlinkSync(seed.link,seed.path);
  for(const seed of seeds)if(seed.mode!==undefined)fs.chmodSync(seed.path,seed.mode);
  process.chdir(root);const service=Object.create(StorageService.prototype);Object.defineProperty(service,'storageRepository',{value:new StorageRepository(new LoggingRepository(undefined,undefined))});Object.defineProperty(service,'logger',{value:new LoggingRepository(undefined,undefined)});
  const data=fixture.omit?{}:{files:fixture.files},steps=[];
  for(let iteration=0;iteration<2;iteration++){let outcome='',error='';try{outcome=await service.handleDeleteFiles(data);}catch(cause){error=cause.message;}steps.push({outcome,error,state:snapshot(seeds)});}
  assert.equal(steps[0].outcome,['missing-field','null-field','object-field'].includes(fixture.name)?'':'success');
  assert.equal(steps[0].state.find(item=>item.path===p('keep.txt')).sha256,crypto.createHash('sha256').update('guard').digest('hex'));
  cases.push({name:fixture.name,seeds,data,steps});
 }
 fs.writeFileSync('/tmp/worker-file-delete-original.json',JSON.stringify({kind:'original_worker_file_delete',root,external,cases}));console.log(JSON.stringify({kind:'original_worker_file_delete',cases:cases.length,steps:cases.length*2,uid:process.getuid()}));
 }finally{process.chdir('/tmp');restore(lastSeeds);fs.rmSync(root,{force:true,recursive:true});fs.rmSync(external,{force:true,recursive:true});}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
