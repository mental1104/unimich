/** 对照真实聚合状态的完整 JSON，保留任务选择、字段省略、日期与数组顺序。 */
import assert from'node:assert/strict';import{readFileSync}from'node:fs';import{resolve}from'node:path';
const summaries=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));assert.equal(summaries.length,2);for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.failed,0);assert.deepEqual(s.cleanup,{remainingFixtures:0,remainingUsers:0,remainingAdminKeys:0,systemConfigurationRestored:true,warningBaselineRestored:true});}
/** evidence 只读取已脱敏协议/观察，不读取会话或数据库私密配置。 */
function evidence(s,file){return JSON.parse(readFileSync(resolve(s.evidence,file),'utf8'));}
const aliases=summaries.map(s=>evidence(s,'aliases.json'));
/** normalize 只替换本轮 ID、合成运行名与提供方地址，保持缺失/null 和所有数组顺序。 */
function normalize(v,a){if(Array.isArray(v))return v.map(x=>normalize(x,a));if(v&&typeof v==='object')return Object.fromEntries(Object.entries(v).map(([k,x])=>[k,normalize(x,a)]));if(typeof v!=='string')return v;for(const[id,label]of Object.entries(a.ids))v=v.replaceAll(id,label);return v.replaceAll(a.runID,'<run>').replaceAll(a.providerRoot,'<provider>');}
const records=summaries.map(s=>evidence(s,'http.json'));assert.equal(records[0].length,records[1].length);let bodies=0;for(let i=0;i<records[0].length;i++){const l=records[0][i],r=records[1][i];assert.equal(r.label,l.label);assert.equal(r.status,l.status);if(l.path==='/api/futo-backups/integrations/immich/status'){assert.deepEqual(normalize(r.response,aliases[1]),normalize(l.response,aliases[0]),l.label);bodies++;}}
assert.deepEqual(evidence(summaries[0],'observations.json'),evidence(summaries[1],'observations.json'));
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,requestsEach:records[0].length,fullHTTPBodies:bodies,independentObservations:1,unverified:['Job execution, queued-job claiming, schedule provisioning and restore','Peer-originated config/library event refresh and multi-instance races','Version failure semantics covered by helper-process unit tests, not altered runtime images','Full FUTO bootstrap and malformed historical configuration corpus']},null,2));
