/** 对照两栈实际 HTTP 正文和独立持久化观察，只归一化合成运行名与测试 UUID。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
const summaries=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));assert.equal(summaries.length,2);
for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.failed,0);assert.deepEqual(s.cleanup,{systemConfigurationRestored:true,warningBaselineRestored:true,remainingFixtures:0,remainingUsers:0,remainingLibraries:0,remainingAdminKeys:0});}
/** evidence 只读取已脱敏的公开协议证据，禁止读取安装凭据与完整私密数据库。 */
function evidence(s,file){return JSON.parse(readFileSync(resolve(s.evidence,file),'utf8'));}
const aliases=summaries.map(s=>evidence(s,'aliases.json'));
/** normalize 保留字段缺失/null、数组顺序和错误详情，只有本轮识别值被替换。 */
function normalize(v,a){if(Array.isArray(v))return v.map(x=>normalize(x,a));if(v&&typeof v==='object')return Object.fromEntries(Object.entries(v).map(([k,x])=>[k,normalize(x,a)]));if(typeof v!=='string')return v;for(const[id,name]of Object.entries(a.ids))v=v.replaceAll(id,name);return v.replaceAll(a.runID,'<run>');}
const records=summaries.map(s=>evidence(s,'http.json'));assert.equal(records[0].length,records[1].length);let bodies=0;
for(const[l,r]of records[0].map((v,i)=>[v,records[1][i]])){assert.equal(r.label,l.label);assert.equal(r.method,l.method);assert.equal(r.status,l.status);if(l.path.startsWith('/api/futo-backups/integrations')){assert.deepEqual(normalize(r.response,aliases[1]),normalize(l.response,aliases[0]),l.label);bodies++;}}
assert.deepEqual(evidence(summaries[0],'observations.json'),evidence(summaries[1],'observations.json'));
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,requestsEach:records[0].length,fullHTTPBodies:bodies,independentObservations:1,unverified:['Repository configuration and aggregated backup status','Real Restic backup/restore and integration rollback','Configuration-file mode and concurrent full configuration updates','Timing equivalence of original asynchronous library snapshots']},null,2));
