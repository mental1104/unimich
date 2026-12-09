/** 执行冻结 Node 原 fs.rm/rimraf，用明确的 syscall/timer 边界注入核对重试层级；不冒充真实 OS 故障。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),timers=require('node:timers');
const root='/tmp/unimich-directory-retry-fixture',id='20000000-0000-4000-8000-000000000001',target=root+'/library/'+id;
const {UVException}=require('internal/errors'),uv=process.binding('uv');
let fault,counts={},delays=[];
// 必须在首次加载 internal/fs/rimraf 前包装原语；非合成根调用完全委托原函数，不影响模块导入。
for(const operation of ['lstat','rmdir','unlink','readdir']){
 const original=fs[operation];
 fs[operation]=function(...args){const callback=args.pop(),full=String(args[0]);if(full===target||full.startsWith(target+'/')){const key=operation+':'+full.slice(target.length);counts[key]=(counts[key]||0)+1;if(fault&&fault.operation===operation&&full===target+fault.suffix&&fault.remaining!==0){if(fault.remaining>0)fault.remaining--;const error=new UVException({errno:uv['UV_'+fault.code],syscall:operation==='readdir'?'scandir':operation,path:full});return process.nextTick(callback,error);}}return original(...args,callback);};
}
const originalTimer=timers.setTimeout;
// 保留原代码传入的 delay，只将测试时钟等待压到零；独立比较所有退避参数，不据此声称墙钟计时通过。
timers.setTimeout=function(callback,delay,...args){if(String(args[0]).startsWith(target)){delays.push(delay);return originalTimer(callback,0,...args);}return originalTimer(callback,delay,...args);};
require('internal/fs/rimraf');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json'),{StorageRepository}=r('./dist/repositories/storage.repository.js'),{LoggingRepository}=r('./dist/repositories/logging.repository.js');
/** main 每次仅一个故障节点，比较原次数、退避、错误和最终合成文件；所有原语恢复限于本测试进程。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_DIRECTORY_RETRY_TEST,'isolated');assert.equal(process.getuid(),65534);
 const definitions=[...['EBUSY','EMFILE','ENFILE','ENOTEMPTY','EPERM'].map(code=>({name:'exhaust-'+code,operation:'rmdir',code,remaining:-1})),{name:'busy-twice',operation:'rmdir',code:'EBUSY',remaining:2},{name:'child-busy-twice',operation:'unlink',suffix:'/child.txt',code:'EBUSY',remaining:2,child:true},{name:'child-busy-exhausted',operation:'unlink',suffix:'/child.txt',code:'EBUSY',remaining:-1,child:true},{name:'unlink-eperm',operation:'unlink',code:'EPERM',remaining:-1,file:true},{name:'unlink-eisdir',operation:'unlink',code:'EISDIR',remaining:-1,file:true},{name:'validation-busy',operation:'lstat',code:'EBUSY',remaining:-1},{name:'scan-emfile',operation:'readdir',code:'EMFILE',remaining:1,child:true}],cases=[];
 const storage=new StorageRepository(new LoggingRepository(undefined,undefined));
 try{for(const definition of definitions){
  fs.rmSync(root,{recursive:true,force:true});fs.mkdirSync(path.dirname(target),{recursive:true});fs.writeFileSync(root+'/keep.txt','keep');
  if(definition.file)fs.writeFileSync(target,'file');else{fs.mkdirSync(target);if(definition.child)fs.writeFileSync(target+'/child.txt','child');}
  counts={};delays=[];fault={operation:definition.operation,suffix:definition.suffix||'',code:definition.code,remaining:definition.remaining};let error='';
  try{await storage.unlinkDir(target,{recursive:true,force:true});}catch(cause){error=cause.message;}
  fault=null;
  const files={target:fs.existsSync(target),child:fs.existsSync(target+'/child.txt'),sentinel:fs.readFileSync(root+'/keep.txt','utf8')};
  if(definition.name==='child-busy-exhausted')assert.equal(counts['unlink:/child.txt'],36);
  if(definition.name==='validation-busy')assert.equal(delays.length,0);
  cases.push({...definition,error,counts,delays,files});
 }}finally{fault=null;fs.rmSync(root,{recursive:true,force:true});}
 fs.writeFileSync('/tmp/worker-directory-retry-original.json',JSON.stringify({kind:'original_worker_directory_retry',root,id,cases}));console.log(JSON.stringify({kind:'original_worker_directory_retry',cases:cases.length,boundaryInjection:true,realOSFaultInjection:false}));
}
main().catch(error=>{console.error(error);process.exitCode=1;});
