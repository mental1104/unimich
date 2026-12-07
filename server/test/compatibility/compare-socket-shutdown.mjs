/** 对照两轮真实Socket关闭及依赖连接释放；保留原版143与Go0和WebSocket关闭码差异，不宣称线协议完全相同。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {dirname} from 'node:path';
/** load 核对实际HTTP、传输状态、API退出和清理的原始回执，耗时仅检查有界而不做性能推断。 */
function load(path,exitCode){
 assert(path?.startsWith('/'));const summary=JSON.parse(fs.readFileSync(path)),root=dirname(path),observed=JSON.parse(fs.readFileSync(root+'/observations.json')),http=JSON.parse(fs.readFileSync(root+'/http.json'));
 assert(summary.assertionsPassed&&!summary.failure&&summary.cleanup.apiReady&&summary.cleanup.originalComposeUnchanged&&summary.cleanup.workerDatabaseRedisUnchanged&&summary.cleanup.ownSessionRemoved&&summary.cleanup.noMediaOrJobsCreated);
 assert.equal(http.length,4);assert.deepEqual(http.map(v=>[v.label,v.method,v.path,v.status]),[['login','POST','/api/auth/login',201],['same-session-after-restart-1','GET','/api/users/me',200],['same-session-after-restart-2','GET','/api/users/me',200],['logout','POST','/api/auth/logout',200]]);
 const process=observed.filter(v=>v.kind==='process');assert.equal(process.length,2);
 for(const cycle of [1,2]){
  const normal=observed.filter(v=>v.cycle===cycle&&v.kind==='socket.io'),half=observed.filter(v=>v.cycle===cycle&&v.kind==='engine.io'),p=process.find(v=>v.cycle===cycle);
  assert.equal(normal.length,6);assert(normal.every(v=>v.connected&&v.disconnected));assert.equal(half.length,2);assert(half.every(v=>v.handshake&&v.closed));
  assert.equal(p.exitCode,exitCode);assert.equal(p.oomKilled,false);assert.equal(p.apiPID,0);assert.equal(p.activeSockets,6);assert.equal(p.halfOpenTransports,2);assert(p.before.postgres>0&&p.before.redis>0);assert.deepEqual(p.released,{postgres:0,redis:0});assert(p.elapsedMs>=0&&p.elapsedMs<22000);
 }
 const restored=observed.filter(v=>v.cycle===3);assert.equal(restored.length,2);assert(restored.every(v=>v.connected&&v.disconnected));
 return{summary,http,observed,process};
}
const source=load(process.argv[2],143),candidate=load(process.argv[3],0);
console.log(JSON.stringify({sourceRunID:source.summary.runID,candidateRunID:candidate.summary.runID,httpRequestsEach:4,cyclesEach:2,authenticatedSocketsEach:12,halfOpenTransportsEach:4,postRestartAuthenticatedSocketsEach:2,dependencyConnectionsReleasedEach:true,persistedSessionUsableEach:true,exitCodes:{source:143,candidate:0},halfOpenCloseCodes:{source:source.observed.filter(v=>v.kind==='engine.io').map(v=>v.closeCode),candidate:candidate.observed.filter(v=>v.kind==='engine.io').map(v=>v.closeCode)},sourceTerminal:source.process,candidateTerminal:candidate.process,wireAndProcessShutdownEquivalent:false,fullX02Accepted:false,unverified:['In-flight media and startup are separate receipts','Full FD/memory leak/load and dependency failure matrix','Full client and scenario acceptance']},null,2));
