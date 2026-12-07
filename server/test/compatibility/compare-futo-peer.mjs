/** 对照双API持锁/排队/显式接管，比较完整稳定HTTP与各连接内事件顺序，不比较跨连接到达时序。 */
import assert from'node:assert/strict';import fs from'node:fs';import{dirname}from'node:path';
/** load 核验真实任务/加密快照及清理回执，按原持锁实例的JobCreate顺序归一化指标任务身份。 */
function load(path){
 assert(path?.startsWith('/'),'Absolute summary required');const root=dirname(path),summary=JSON.parse(fs.readFileSync(path,'utf8'));assert(summary.assertionsPassed&&!summary.failed&&!summary.failure);assert.equal(summary.stableRequests,15);for(const key of['peerRemoved','originalOwnerRestored','originalComposeUnchanged','ownedRowsAndRootRemoved','ownedCacheRemoved','workerDatabaseRedisUnchanged'])assert(summary.cleanup[key]);
 /** read 读取固定名称的已脱敏回执，不访问Compose或安装秘密。 */
 const read=name=>JSON.parse(fs.readFileSync(root+'/'+name+'.json','utf8')),aliases=read('aliases'),http=read('http'),frames=read('events'),observations=read('observations');
 let metric=0;for(const frame of frames.filter(v=>v.role==='api'&&v.generation===1)){const event=JSON.parse(frame.name);if(event.type==='JobCreate'&&event.job.name==='repository-sync-metrics')aliases.ids[event.job.id]='<metrics:'+(++metric)+'>';}
 assert.equal(metric,2);
 /** normalize 保留字段、类型及顺序，仅替换本轮身份/合成根和真实UTC生命周期时间。 */
 function normalize(value,key=''){
  if(Array.isArray(value))return value.map(v=>normalize(v,key));if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));if(typeof value!=='string')return value;
  if(['queuedAt','start','end'].includes(key)){assert.match(value,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);return '<actual-UTC-time>';}
  let text=value.split(aliases.runID).join('<run>');for(const[id,label]of Object.entries(aliases.ids))text=text.split(id).join(label);return text;
 }
 const stable=http.filter(v=>!v.label.startsWith('poll-')&&v.path.startsWith('/api/futo-backups/')).map(v=>normalize({endpoint:v.endpoint,label:v.label,method:v.method,path:v.path,status:v.status,response:v.response}));assert.equal(stable.length,14);
 const events={},ticks={};for(const frame of frames){assert.deepEqual(frame.args,[]);const event=JSON.parse(frame.name),key=frame.role+':'+frame.generation;if(event.type==='JobTick'){ticks[key]=(ticks[key]??0)+1;continue;}(events[key]??=[]).push(JSON.stringify(normalize(event)));}
 for(const key of['api:1','api-peer:1','api:2','api-peer:2'])assert(events[key]?.length>0,'Missing endpoint event stream');
 assert.equal(observations.length,1);assert(observations[0].onlyOriginalOwnerExecuted&&observations[0].remoteJobCreateReceivedOnBothAPIs&&observations[0].restartTakeover&&observations[0].strandedQueuedJobMarkedIncomplete&&observations[0].installationIdentityUnchanged);assert.equal(observations[0].realSnapshots,2);assert.equal(observations[0].automaticFailoverClaimed,false);
 return{summary,stable,events,ticks,observations};
}
const source=load(process.argv[2]),candidate=load(process.argv[3]);assert.deepEqual(candidate.stable,source.stable);assert.deepEqual(candidate.events,source.events);assert.deepEqual(candidate.observations,source.observations);
console.log(JSON.stringify({referenceRun:source.summary.runID,candidateRun:candidate.summary.runID,stableRequestsEach:15,fullStableFutoHTTPBodies:14,eventsComparedPerStack:Object.values(source.events).reduce((n,v)=>n+v.length,0),eventStreamCounts:Object.fromEntries(Object.entries(source.events).map(([k,v])=>[k,v.length])),progressTicksObservedOnly:[source.ticks,candidate.ticks],allRequests:[source.summary.requests,candidate.summary.requests],pollRequests:[source.summary.pollRequests,candidate.summary.pollRequests],realCompletedBackupsEach:2,independentlyOpenedSnapshotsEach:2,queuedObservationMs:1000,explicitRestartTakeover:true,strandedQueuedMarkedIncomplete:true,originalOwnerRestored:true,noAutomaticFailoverClaim:true,unverified:['Running cancellation/event callback transport is not exercised; original Immich has no internal-event callback wiring','Automatic leadership retry/failover is not claimed','Network/DB/Redis failure, mixed-version/API scaling and full client/scenario gates']},null,2));
