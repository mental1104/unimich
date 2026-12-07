/** 对照真实后端 HTTP 正文及 FUTO JSON 事件名；只归一化本轮 UUID、合成目录与协议替身地址。 */
import assert from'node:assert/strict';import{readFileSync}from'node:fs';import{resolve}from'node:path';
const summaries=process.argv.slice(2).map(file=>JSON.parse(readFileSync(resolve(file),'utf8')));assert.equal(summaries.length,2);
for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.failed,0);assert.deepEqual(s.cleanup,{remainingUsers:0,remainingBackendFixtures:0,remainingAdminKeys:0,telemetryBaselineRestored:true,noLocalDirectoriesCreated:true});}
/** evidence 读取公开协议/观察证据，不读取管理员登录文件或提供方 Cookie。 */
function evidence(summary,file){return JSON.parse(readFileSync(resolve(summary.evidence,file),'utf8'));}
const aliases=summaries.map(s=>evidence(s,'aliases.json'));
/** normalize 保留字段缺失/null、错误封套、数组及事件顺序；仅替换两个栈独立生成的识别值。 */
function normalize(value,alias){if(Array.isArray(value))return value.map(x=>normalize(x,alias));if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,v])=>[key,normalize(v,alias)]));if(typeof value!=='string')return value;for(const[id,label]of Object.entries(alias.backendIds))value=value.replaceAll(id,label);return value.replaceAll(alias.runID,'<run>').replaceAll(new URL(alias.providerRoot).host,'<provider-authority>').replaceAll(new URL(alias.redirectRoot).host,'<redirect-authority>');}
const rows=summaries.map(s=>evidence(s,'http.json'));assert.equal(rows[0].length,rows[1].length);let bodies=0;
for(const left of rows[0].filter(r=>r.path.startsWith('/api/futo-backups/backend'))){const right=rows[1].find(x=>x.label===left.label);assert(right,left.label);assert.equal(right.method,left.method,left.label);assert.equal(right.status,left.status,left.label);assert.deepEqual(normalize(right.response,aliases[1]),normalize(left.response,aliases[0]),left.label);bodies++;}
const frames=summaries.map(s=>evidence(s,'frames.json'));let events=0;
for(const label of ['admin','admin-key']){const selected=frames.map(f=>f.filter(x=>x.label===label&&x.name.startsWith('{"type":"BackendCreate"')));assert.equal(selected[0].length,7);assert.deepEqual(normalize(selected[1],aliases[1]),normalize(selected[0],aliases[0]));events+=selected[0].length;}
const observations=summaries.map(s=>evidence(s,'observations.json'));assert.equal(observations[0].length,1);assert.deepEqual(observations[0],observations[1]);
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,requestsEach:rows[0].length,fullHTTPBodies:bodies,exactSocketIOEventNames:events,independentObservations:1,normalization:['Only generated backend UUIDs, synthetic run paths and independently bound provider URLs'],unverified:['Real FUTO/S3 authorization, repository provisioning and Restic lifecycle','Production TLS/custom CA, default discovery success, wide URL/credential/Unicode and network timeout corpus','Mixed-version/multi-process Redis delivery and bootstrap-failure sockets','Maintenance-mode FUTO gateway and full FUTO module startup']},null,2));
