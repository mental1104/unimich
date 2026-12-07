/** 独立官方 BullMQ/文件读取器，只操作本轮库 ID、原独立队列及已登记的 1970 合成目录。 */
import assert from 'node:assert/strict';import {execFileSync}from'node:child_process';
/** iphonePreparationFixture 为已核验的 identity/runID/libraryId 创建受控工具；返回 JSON，不调用应用服务。 */
export function iphonePreparationFixture(identity,runID,libraryId){assert.match(identity.project,/^immich-contract-[a-f0-9]{10}$/);assert.match(runID,/^iphoneprep1970-[0-9]+-[a-f0-9]+$/);assert.match(libraryId,/^[a-f0-9-]{36}$/);
 /** control 对 action/data 执行独立队列或本轮文件动作；失败抛出，禁止对活动任务强制删除。 */
 return function control(action,data={}){
 const worker=JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1']))[0];assert.equal(worker.Image,identity.worker);assert.equal(worker.Config.Labels['com.docker.compose.project'],identity.project);assert(worker.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
 const program=`const fs=require('fs'),crypto=require('crypto'),assert=require('assert/strict'),{Queue}=require('/usr/src/app/server/node_modules/bullmq');let input='';process.stdin.on('data',x=>input+=x).on('end',async()=>{let q;try{const v=JSON.parse(input),root='/data/'+v.runID;assert.match(v.runID,/^iphoneprep1970-[0-9]+-[a-f0-9]+$/);assert.match(v.libraryId,/^[a-f0-9-]{36}$/);q=new Queue('fork-iphone-fingerprints',{connection:{host:process.env.REDIS_HOSTNAME||'redis',port:Number(process.env.REDIS_PORT||6379),password:process.env.REDIS_PASSWORD||undefined,db:Number(process.env.REDIS_DBINDEX||0)},prefix:'immich_bull',skipMetasUpdate:true,defaultJobOptions:{attempts:1,removeOnComplete:false,removeOnFail:false,stackTraceLimit:0}});const client=await q.getBackend().client,key=q.toKey('continuation-'+v.libraryId);let result;
 const file=n=>{assert(Number.isInteger(n)&&n>=0&&n<20);return root+'/'+String(n).padStart(2,'0')+'.png';};
 const fingerprint=p=>{const b=fs.readFileSync(p),info=fs.statSync(p);return{path:p,bytes:b.length,sha1:crypto.createHash('sha1').update(b).digest('hex'),sha256:crypto.createHash('sha256').update(b).digest('hex'),mtime:info.mtimeMs};};
 if(v.action==='snapshot'){result={paused:await q.isPaused(),control:await client.hgetall(key),meta:await client.hgetall(q.toKey('meta')),pendingIDs:(await q.getJobs(['active','waiting','prioritized','delayed','paused'],0,-1,true)).map(j=>j.id)};}
 else if(v.action==='job'){const j=await q.getJob(v.libraryId);result=j?{id:j.id,name:j.name,data:j.data,opts:j.opts,progress:j.progress,returnvalue:j.returnvalue,state:await j.getState(),attemptsMade:j.attemptsMade,failedReason:j.failedReason||null,timestamp:j.timestamp}:null;}
 else if(v.action==='events'){const rows=await client.xrange(q.toKey('events'),'-','+');result={readAt:Date.now(),entries:rows.map(([id,fields])=>({id,fields:Object.fromEntries(Array.from({length:fields.length/2},(_,i)=>[fields[i*2],fields[i*2+1]]))})).filter(row=>row.fields.jobId===v.libraryId)};}
 else if(v.action==='pause'){await q.pause();result=true;}
 else if(v.action==='delayed'){assert.equal(await q.getJob(v.libraryId),undefined);await q.add('prepare',{libraryId:v.libraryId,limit:4},{jobId:v.libraryId,delay:600000});result=true;}
 else if(v.action==='remove-job'){const j=await q.getJob(v.libraryId);if(j){assert.equal(j.data.libraryId,v.libraryId);assert.notEqual(await j.getState(),'active');await j.remove();}result=true;}
 else if(v.action==='control'){assert(v.data.fields&&Object.values(v.data.fields).every(x=>typeof x==='string'));await client.del(key);if(Object.keys(v.data.fields).length)await client.hset(key,v.data.fields);result=true;}
 else if(v.action==='restore'){assert.deepEqual((await q.getJobs(['active','waiting','prioritized','delayed','paused'],0,-1,true)).map(j=>j.id),v.data.pendingIDs);await client.del(key);if(Object.keys(v.data.control).length)await client.hset(key,v.data.control);if(v.data.paused)await q.pause();else await q.resume();await client.del(q.toKey('meta'));if(Object.keys(v.data.meta).length)await client.hset(q.toKey('meta'),v.data.meta);result=true;}
 else if(v.action==='files'){assert(!fs.existsSync(root));fs.mkdirSync(root);const sharp=require('/usr/src/app/server/node_modules/sharp');result=[];for(let n=0;n<10;n++){await sharp({create:{width:32+n,height:24,channels:3,background:{r:20+n*12,g:80,b:140}}}).withExif({IFD2:{DateTimeOriginal:'1970:01:02 03:04:05'}}).png().toFile(file(n));fs.utimesSync(file(n),86400,86400);result.push(fingerprint(file(n)));}}
 else if(v.action==='files-proof'){result=[];for(let n=0;n<10;n++)result.push(fingerprint(file(n)));}
 else if(v.action==='hide-file'){assert(!fs.existsSync(file(v.data.index)+'.held'));fs.renameSync(file(v.data.index),file(v.data.index)+'.held');result=true;}
 else if(v.action==='restore-file'){assert(!fs.existsSync(file(v.data.index)));fs.renameSync(file(v.data.index)+'.held',file(v.data.index));result=true;}
 else if(v.action==='export-file'){result=fs.readFileSync(file(v.data.index)).toString('base64');}
 else if(v.action==='cleanup-files'){assert(fs.existsSync(root));assert(fs.readdirSync(root).every(n=>/^[0-9]{2}\\.png$/.test(n)));fs.rmSync(root,{recursive:true});result=true;}
 else throw Error('Unsupported fixture action');process.stdout.write(JSON.stringify(result));}catch(error){process.stderr.write(error.stack);process.exitCode=1;}finally{if(q)await q.close();}});`;
 return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify({action,data,runID,libraryId}),encoding:'utf8',timeout:60000,maxBuffer:4*1024*1024}));
 };
}
