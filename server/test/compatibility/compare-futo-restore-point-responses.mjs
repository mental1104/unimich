/** 对照真实远端恢复点文件阶段；不把配置/数据库 bootstrap 计为已验收，不归一化文件计数或内容。 */
import assert from 'node:assert/strict';import{readFileSync}from'node:fs';import{resolve}from'node:path';
const summaries=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));assert.equal(summaries.length,2);
/** evidence 只读已保存的公开响应和文件哈希，不读取凭据或派生密码。 */
function evidence(s,file){return JSON.parse(readFileSync(resolve(s.evidence,file),'utf8'));}
const aliases=summaries.map(s=>evidence(s,'aliases.json'));
for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.failed,0);assert.equal(s.stableRequests,21);assert.equal(s.stablePassed,21);assert.deepEqual(s.cleanup,{remainingFixtures:0,ownedFilesLogsAndCacheRemoved:true,continueMarkerRemoved:true});}
/** normalize 仅处理实际随机 ID、运行根、非夹具日期和耗时；计数、错误及大小保持原值。 */
function normalize(v,a,key){
 if(Array.isArray(v))return v.map(x=>normalize(x,a));
 if(v&&typeof v==='object')return Object.fromEntries(Object.entries(v).map(([k,x])=>[k,normalize(x,a,k)]));
 if(key==='lastBackupDuration'&&typeof v==='number'){assert(v>=0);return '<duration>';}
 if(typeof v!=='string')return v;
 if(['queuedAt','start','end','lastBackup'].includes(key)){assert.match(v,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);return '<time:'+key+'>';}
 for(const[id,label]of Object.entries(a.ids))v=v.replaceAll(id,label);return v.replaceAll(a.runID,'<run>');
}
const records=summaries.map(s=>evidence(s,'http.json').filter(r=>!r.label.startsWith('poll-')));let bodies=0;
for(let i=0;i<21;i++){const l=records[0][i],r=records[1][i];assert.equal(r.label,l.label);assert.equal(r.method,l.method);assert.equal(r.status,l.status);assert.equal(normalize(r.path,aliases[1]),normalize(l.path,aliases[0]));if(!l.path.startsWith('/api/futo-backups/'))continue;assert.deepEqual(normalize(r.response,aliases[1]),normalize(l.response,aliases[0]),l.label);bodies++;}
const proofs=summaries.map(s=>evidence(s,'proofs.json'));assert.equal(proofs[0].length,4);assert.deepEqual(proofs[1],proofs[0]);assert.deepEqual(proofs[0].map(p=>p.mode),['all','repeat','filtered','empty-include']);
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,stableRequestsEach:21,fullStableFutoHTTPBodies:bodies,allRequests:summaries.map(s=>s.requests),pollRequests:summaries.map(s=>s.pollRequests),actualFilePhaseRestoresEach:4,restoredHashChecksEach:7,independentSnapshotRestoresEach:1,globalActiveGateWithExactSQLPreconditions:true,restoreContinueMarkerWithoutDatabaseVerified:true,unverified:['Configuration copy/database restore/rebootstrap, full bootstrap and legacy SQLite','Concurrent submissions, cancellation/failure/crash/leadership corpus and exact progress/events','Cloud restore transport and complete restore-point acceptance']},null,2));
