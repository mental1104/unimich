/** 元数据队列只读验收工具：原 SQL 作为独立统计依据，协议夹具仅写入已暂停的隔离队列，不调用 TypeScript 应用。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';

/** createQueueProgressClient 创建本轮状态对象。
 * options 包含独立 request/sql 函数、仓库外 output、已核验的 identity、固定 runID、repository 和管理员会话 token。
 * 返回 sample/pause/seed/restore/hash 方法；只有 seed 写入本轮协议任务，restore 只删这些精确任务并恢复原暂停状态。
 */
export function createQueueProgressClient(options){
 const {request,sql,output,identity,runID,repository,token,hashEnabled}=options,pauses=[],owned=[];
 /** literal 只编码本轮 UUID/路径，供只读 SQL 使用；不把远端响应拼成可执行语句。 */
 function literal(value){return "'"+value.replaceAll("'","''")+"'";}
 /** control 在已核验 worker 镜像内通过官方 BullMQ 执行固定 action，queue 只允许 library/metadataExtraction。
  * data 为本轮路径、精确任务ID或原暂停标记；不使用全局清空、内部 Redis 状态写入或应用业务函数。
  */
 function control(action,queue,data={}){
  const program=`const {Queue}=require('/usr/src/app/server/node_modules/bullmq');let input='';process.stdin.on('data',x=>input+=x).on('end',async()=>{let q;try{const v=JSON.parse(input);if(!['library','metadataExtraction'].includes(v.queue)||!/^library1970-[0-9]+-[a-f0-9]+$/.test(v.runID))throw Error('Invalid fixture');q=new Queue(v.queue,{connection:{host:process.env.REDIS_HOSTNAME||'redis',port:Number(process.env.REDIS_PORT||6379),password:process.env.REDIS_PASSWORD||undefined,db:Number(process.env.REDIS_DBINDEX||0)},prefix:'immich_bull',skipMetasUpdate:true});if(v.action==='pause'){if(await q.getActiveCount())throw Error('Fixture requires quiescent queue');await q.pause();}else if(v.action==='seed'){if(v.queue!=='library'||!await q.isPaused())throw Error('Invalid seed target');for(const item of v.data.jobs)await q.add(item.name,{...item.data,testRun:v.runID},item.opts);}else if(v.action==='remove'){for(const id of v.data.ids){if(!/^[0-9]+$/.test(id))throw Error('Invalid job ID');const job=await q.getJob(id);if(job){if(job.data.testRun!==v.runID)throw Error('Foreign job');await job.remove();}}}else if(v.action==='restore'){if(v.data.paused)await q.pause();else await q.resume();}else if(v.action!=='snapshot')throw Error('Unknown action');const jobs=await q.getJobs(['active','waiting','delayed','prioritized','paused'],0,-1,true);process.stdout.write(JSON.stringify({paused:await q.isPaused(),version:await q.getVersion(),jobs:jobs.map(x=>({id:x.id,name:x.name,data:x.data}))}));}catch(e){process.stderr.write(e.stack);process.exitCode=1;}finally{if(q)await q.close();}});`;
  return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify({action,queue,data,runID}),encoding:'utf8',timeout:15000,maxBuffer:10*1024*1024}));
 }
 /** pause 保存 queue 的真实原暂停状态后暂停，调用者最终必须 restore；只接受当前没有既有任务的队列夹具。 */
 function pause(queue){const before=control('snapshot',queue);assert.equal(before.jobs.length,0,'Progress fixture requires empty queue');pauses.push({queue,...before});const after=control('pause',queue);assert(after.paused);assert.equal(after.version,before.version);}
 /** seed 在暂停图库队列放入重复/延迟/优先/非导入/未知图库路径；返回原统计应考虑的去重候选。 */
 function seed(libraryID,knownPath){
  const pathA='/external/'+runID+'/pending-a.svg',pathB='/external/'+runID+'/pending-b.svg',missing='00000000-0000-4000-8000-000000000001';
  const jobs=[{name:'LibrarySyncFiles',data:{libraryId:libraryID,paths:[knownPath,pathA,pathA]}},{name:'LibrarySyncFiles',data:{libraryId:libraryID,paths:[pathA,pathB]},opts:{delay:3600000}},{name:'LibrarySyncFiles',data:{libraryId:missing,paths:[pathA]},opts:{priority:1}},{name:'LibraryScanAssetsQueueAll',data:{libraryId:libraryID,paths:[pathB+'-ignored']}}];
  const after=control('seed','library',{jobs});for(const job of after.jobs.filter(x=>x.data.testRun===runID))owned.push({queue:'library',id:job.id});assert.equal(owned.length,4);writeFileSync(resolve(output,'queue-pending-fixture.json'),JSON.stringify(after,null,2));return [{libraryId:libraryID,path:knownPath},{libraryId:libraryID,path:pathA},{libraryId:libraryID,path:pathB},{libraryId:missing,path:pathA}];
 }
 /** restore 先删本轮精确协议任务，再按原状态恢复两个队列；HTTP 上传的元数据任务正常留给原 worker 执行。 */
 function restore(){for(const queue of ['library','metadataExtraction']){const ids=owned.filter(x=>x.queue===queue).map(x=>x.id);if(ids.length){const after=control('remove',queue,{ids});assert(!after.jobs.some(x=>ids.includes(x.id)));for(let i=owned.length-1;i>=0;i--)if(owned[i].queue===queue)owned.splice(i,1);}}for(const before of pauses.splice(0).reverse()){const after=control('restore',before.queue,{paused:before.paused});assert.equal(after.paused,before.paused);assert.equal(after.version,before.version);}}
 /** oracle 将原仓库流水线 SQL 作为只读依据，pending 是本轮已知去重路径；元数据总计独立由原账本逐行归类。 */
 function oracle(pending){
  const source=readFileSync(resolve(repository,'server/src/repositories/asset-job.repository.ts'),'utf8'),start=source.indexOf('WITH facts AS ('),end=source.indexOf('`.execute(this.db);',start);assert(start>0&&end>start);let query=source.slice(start,end).trim();query=query.replace('${pendingLibraryImports.map(({ libraryId }) => libraryId)}','ARRAY['+pending.map(x=>literal(x.libraryId)).join(',')+']').replace('${pendingLibraryImports.map(({ path }) => path)}','ARRAY['+pending.map(x=>literal(x.path)).join(',')+']');assert(!query.includes('${'));
  const rows=JSON.parse(sql('BEGIN READ ONLY; SELECT COALESCE(json_agg(row_to_json(p)),\'[]\'::json) FROM ('+query+') p; COMMIT;'));
  const result={total:0,completed:0,queued:0,running:0,failed:0,skipped:0,notStarted:0,pipeline:{}};for(const name of ['library','thumbnailGeneration','smartSearch','faceDetection','ocr','duplicateDetection','nikonPairing','facialRecognition'])result.pipeline[name]={total:0,completed:0,blocked:0,failed:0,queued:0,running:0,notStarted:0,unit:name==='facialRecognition'?'faces':'assets'};
  for(const {name,...row}of rows)result.pipeline[name]=row;
  const assets=JSON.parse(sql('BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object(\'task\',t.status,\'legacy\',j."metadataExtractedAt" IS NOT NULL)),\'[]\'::json) FROM asset a LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"=\'metadata-extraction\' LEFT JOIN asset_job_status j ON j."assetId"=a.id WHERE a."deletedAt" IS NULL; COMMIT;'));
  for(const a of assets){result.total++;if(a.task==='completed'||a.task===null&&a.legacy)result.completed++;else if(['queued','running','failed','skipped'].includes(a.task))result[a.task]++;else if(a.task===null&&!a.legacy)result.notStarted++;}return result;
 }
 /** sample 等待已完成元数据资产的真实缩略图产物，再对照 label 的公开响应与原 SQL；pending 不包含被忽略的非导入任务。 */
 async function sample(label,pending=[]){
  const end=Date.now()+60000;while(sql('SELECT count(*) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"=\'metadata-extraction\' AND t.status=\'completed\' WHERE a."deletedAt" IS NULL AND a.visibility!=\'hidden\' AND (a.thumbhash IS NULL OR NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type=\'preview\') OR NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type=\'thumbnail\'));')!=='0'){assert(Date.now()<end,'Thumbnail terminal not reached');await new Promise(ok=>setTimeout(ok,200));}
  const expected=oracle(pending),response=(await request('queue-progress-'+label,'GET','/api/queues/metadataExtraction',200,undefined,token)).body;assert.deepEqual(response.metadataProgress,expected);assert.deepEqual(oracle(pending),expected,'Fixture progress changed during request');writeFileSync(resolve(output,'queue-progress-oracle-'+label+'.json'),JSON.stringify(expected,null,2));return expected;
 }
 /** hash 对 label 检查原环境开关是否投影指纹统计；启用时与只读 SQL 核对，但不清缓存来强制刷新；返回原指纹计数或未启用时的 undefined。 */
 async function hash(label){const response=(await request('queue-hash-'+label,'GET','/api/queues/library',200,undefined,token)).body;if(hashEnabled){const expected=JSON.parse(sql('SELECT json_build_object(\'total\',count(DISTINCT a.id),\'indexed\',count(DISTINCT a.id) FILTER (WHERE m."assetId" IS NOT NULL)) FROM asset a LEFT JOIN asset_metadata m ON m."assetId"=a.id AND m.key=\'fork:external-content-sha1-v1\' WHERE a."libraryId" IS NOT NULL AND a."deletedAt" IS NULL;'));assert.deepEqual(response.externalContentHashProgress,expected);}else assert.equal('externalContentHashProgress' in response,false);return response.externalContentHashProgress;}
 return {sample,pause,seed,restore,hash};
}
