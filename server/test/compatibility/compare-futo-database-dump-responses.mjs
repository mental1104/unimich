/** 比较两个已完成的隔离数据库备份运行；仅归一化随机身份、时间及独立快照已证明的字节数。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const summaries=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));
assert.equal(summaries.length,2,'Reference and candidate summaries are required');
/** evidence 读取既有公开运行证据，不读取凭据或重新执行备份。 */
function evidence(s,file){return JSON.parse(readFileSync(resolve(s.evidence,file),'utf8'));}
const aliases=summaries.map(s=>evidence(s,'aliases.json'));
for(const s of summaries){
 assert(s.assertionsPassed);assert.equal(s.failed,0);assert.equal(s.stableRequests,17);assert.equal(s.stablePassed,17);
 assert.deepEqual(s.cleanup,{remainingFixtures:0,remainingFiles:0,systemConfigurationRestored:true,ownedShadowDatabaseRemoved:true,seedTableRemoved:true,ownedJobLogsRemoved:true,ownedCacheRemoved:true});
 const proofs=evidence(s,'proofs.json');assert.equal(proofs.length,2);
 for(const [i,p] of proofs.entries()){
  assert.equal(p.stage,i+1);assert(p.shadowRestored&&p.seedValueVerified);assert(p.gzipBytes>0&&p.sqlBytes>p.gzipBytes);
  assert.match(p.gzipSHA256,/^[0-9a-f]{64}$/);assert.equal(p.scopedExclusionApplied,i===1);assert.equal(p.backupFiles,9);
 }
}
/** normalize 保留错误、计数和字段形状；大小必须精确等于本侧独立工具的结果才能归一化。 */
function normalize(v,a,key){
 if(Array.isArray(v))return v.map(x=>normalize(x,a));
 if(v&&typeof v==='object')return Object.fromEntries(Object.entries(v).map(([k,x])=>[k,normalize(x,a,k)]));
 if(typeof v==='number'&&key==='totalBytesProcessed'){
  const p=a.proofs.find(p=>p.backupBytes===v);assert(p,'Backup bytes must equal independently restored snapshot files');return '<backup-bytes:'+p.stage+'>';
 }
 if(typeof v==='number'&&key==='sizeBytes'&&v>0){const p=a.proofs.find(p=>p.rawRepositorySize===v);assert(p,'Metrics must equal independent raw-data statistics');return '<repository-bytes:'+p.stage+'>';}
 if(typeof v==='number'&&key==='lastBackupDuration'){assert(v>=0);return '<duration-ms>';}
 if(typeof v!=='string')return v;
 if(['queuedAt','start','end','lastBackup'].includes(key)){assert.match(v,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);return '<time:'+key+'>';}
 for(const[id,label]of Object.entries(a.ids))v=v.replaceAll(id,label);
 return v.replaceAll(a.runID,'<run>');
}
const records=summaries.map(s=>evidence(s,'http.json').filter(r=>!r.label.startsWith('poll-')));
let bodies=0;
for(let i=0;i<17;i++){
 const l=records[0][i],r=records[1][i];assert.equal(r.label,l.label);assert.equal(r.method,l.method);assert.equal(r.status,l.status);
 assert.equal(normalize(r.path,aliases[1]),normalize(l.path,aliases[0]));
 if(!l.path.startsWith('/api/futo-backups/'))continue;
 assert.deepEqual(normalize(r.response,aliases[1]),normalize(l.response,aliases[0]),l.label);bodies++;
}
const lifecycle=[],ticks=[],configurationEvents=[];
for(let side=0;side<2;side++){
 const rows=[],configuration=[];let count=0;
 for(const frame of evidence(summaries[side],'events.json')){
  assert.equal(frame.label,'admin','Photo namespace must not receive FUTO events');assert.deepEqual(frame.args,[]);const event=JSON.parse(frame.name);
  if(event.type==='JobTick'){count++;assert(event.progress.percentDone===null||(event.progress.percentDone>=0&&event.progress.percentDone<=1));continue;}
  // 图库创建可能触发后台配置刷新；保留原始帧，配置刷新不作为任务生命周期排序的前提。
  if(event.type==='RepositoryUpdate'&&event.repository.configuration){configuration.push(normalize(event,aliases[side]));continue;}
  rows.push(normalize(event,aliases[side]));
 }
 lifecycle.push(rows);ticks.push(count);configurationEvents.push(configuration.length);
}
assert.deepEqual(lifecycle[1],lifecycle[0],'Ordered job lifecycle and metrics must match');
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,stableRequestsEach:17,fullStableFutoHTTPBodies:bodies,allRequests:summaries.map(s=>s.requests),pollRequests:summaries.map(s=>s.pollRequests),comparedLifecycleEvents:lifecycle[0].length,progressTicksObservedOnly:ticks,configurationRefreshEventsObservedOnly:configurationEvents,realDatabaseDumpsEach:2,independentSiblingDatabaseRestoresEach:2,retentionAndScopedExclusionsVerified:true,unverified:['Restore-from-point, configuration copy, database restore/rebootstrap and legacy SQLite migration','Dump/compression/cleanup failure and cancellation corpus, exact progress, cloud transport','Cross-instance leadership and crash recovery; full contract acceptance remains incomplete']},null,2));
