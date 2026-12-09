/** 只读核验原生worker镜像：Go入口、ELF程序和TS应用缺失；不启动消费者或挂载业务目录。
 * 输入为不可变镜像sha256，输出公开检查收据；临时未启动容器及文件只属于本轮。
 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
const image=process.argv[2];assert.match(image||'',/^sha256:[a-f0-9]{64}$/);
const config=JSON.parse(execFileSync('docker',['image','inspect',image]))[0];assert.deepEqual(config.Config.Entrypoint,['/usr/local/bin/unimich-worker']);
const name='unimich-native-worker-check-'+randomBytes(6).toString('hex'),temporary=fs.mkdtempSync(path.join(os.tmpdir(),'unimich-worker-image-'));
try{
 execFileSync('docker',['create','--name',name,'--network','none',image],{stdio:'pipe'});
 execFileSync('docker',['cp',name+':/usr/local/bin/unimich-worker',temporary+'/worker'],{stdio:'pipe'});
 const binary=fs.readFileSync(temporary+'/worker');assert(binary.subarray(0,4).equals(Buffer.from([127,69,76,70])));
 for(const item of ['/usr/src/app/server/dist','/usr/src/app/server/src','/usr/local/libexec/unimich-microservices.mjs']){
  let missing=false;try{execFileSync('docker',['cp',name+':'+item,temporary+'/unexpected'],{stdio:'pipe'});}catch(error){missing=/Could not find|not found|No such file/i.test(String(error.stderr));}assert(missing,'TypeScript runtime exists or inspection failed');
 }
 console.log(JSON.stringify({image,entrypoint:config.Config.Entrypoint,goSHA256:createHash('sha256').update(binary).digest('hex'),typescriptBackendIncluded:false,size:config.Size}));
}finally{try{execFileSync('docker',['rm','--volumes',name],{stdio:'pipe'});}finally{fs.rmSync(temporary,{recursive:true,force:true});}}
