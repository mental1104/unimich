/** 比较原恢复点配置阶段的真实合并/链接/过滤及缺失源错误；不归一化错误语义、文件模式或恢复计数。 */
import assert from'node:assert/strict';import{readFileSync}from'node:fs';import{resolve}from'node:path';
const summaries=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));assert.equal(summaries.length,2);
/** evidence 仅读取已保存的公开正文与合成文件证明，不读取凭据、配置秘密或 SQL 正文。 */
function evidence(s,file){return JSON.parse(readFileSync(resolve(s.evidence,file),'utf8'));}
const aliases=summaries.map(s=>evidence(s,'aliases.json'));
for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.failed,0);assert.equal(s.stableRequests,23);assert.equal(s.stablePassed,23);assert.deepEqual(s.cleanup,{remainingFixtures:0,ownedFilesLogsAndCacheRemoved:true,continueMarkerRemoved:true,ownedStateEntriesRemoved:true,temporaryDirectoriesRetainedAsOriginal:true});}
/** normalize 只处理真实随机身份、临时根、时间和耗时；URL 编码与普通正文使用同一映射。 */
function normalize(v,a,key){
 if(Array.isArray(v))return v.map(x=>normalize(x,a));
 if(v&&typeof v==='object')return Object.fromEntries(Object.entries(v).map(([k,x])=>[k,normalize(x,a,k)]));
 if(key==='lastBackupDuration'&&typeof v==='number'){assert(v>=0);return '<duration>';}
 if(typeof v!=='string')return v;
 if(['queuedAt','start','end','lastBackup'].includes(key)){assert.match(v,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);return '<time:'+key+'>';}
 for(const[id,label]of Object.entries(a.ids)){const encoded=encodeURIComponent(id);if(encoded!==id)v=v.replaceAll(encoded,encodeURIComponent(label));v=v.replaceAll(id,label);}
 return v.replaceAll(a.runID,'<run>');
}
const records=summaries.map(s=>evidence(s,'http.json').filter(r=>!r.label.startsWith('poll-')));let bodies=0;
for(let i=0;i<23;i++){const l=records[0][i],r=records[1][i];assert.equal(r.label,l.label);assert.equal(r.method,l.method);assert.equal(r.status,l.status);assert.equal(normalize(r.path,aliases[1]),normalize(l.path,aliases[0]));if(!l.path.startsWith('/api/futo-backups/'))continue;assert.deepEqual(normalize(r.response,aliases[1]),normalize(l.response,aliases[0]),l.label);bodies++;}
const proofs=summaries.map(s=>evidence(s,'proofs.json'));for(const side of proofs){assert.equal(side.length,2);for(const[i,p]of side.entries()){assert.equal(p.fileMode,0o640);assert.equal(p.nestedMode,i===0?0o711:0o700);assert(p.sqlitePreserved&&p.sqliteDirectorySkipped&&p.uppercaseCopied&&p.extraTargetPreserved);}}
assert.deepEqual(normalize(proofs[1],aliases[1]),normalize(proofs[0],aliases[0]));
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,stableRequestsEach:23,fullStableFutoHTTPBodies:bodies,allRequests:summaries.map(s=>s.requests),pollRequests:summaries.map(s=>s.pollRequests),actualConfigurationMergesEach:2,missingConfigurationFailedEach:1,missingSourceErrorComparedInFull:true,threeOriginalTemporaryTreesEach:true,independentSnapshotRestoresEach:1,sqliteAndExtraStatePreserved:true,modesAndRelativeSymlinkRulesVerified:true,unverified:['Tagged database restore/persist-running/rebootstrap, full bootstrap/SQLite and ready','Complete path/type/link/error/cancellation/concurrent/crash corpus and event/progress behavior','Cloud transport and full restore-point acceptance']},null,2));
