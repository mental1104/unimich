/** 对照原计划列表完整正文；只归一化本轮 UUID，缺失身份生成的随机预设已由各端独立 Node 断言验证。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const summaries=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));
assert.equal(summaries.length,2);
for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.failed,0);assert.deepEqual(s.cleanup,{remainingFixtures:0,remainingUsers:0,remainingKeys:0,installationIdentityRestored:true});}
/** evidence 读取已脱敏的公开协议和夹具别名，不访问私有身份恢复文件。 */
function evidence(s,file){return JSON.parse(readFileSync(resolve(s.evidence,file),'utf8'));}
const aliases=summaries.map(s=>evidence(s,'aliases.json'));
/** normalize 只替换本轮 UUID 和运行名称，不重排数组或改变 null/缺失字段。 */
function normalize(value,alias){
 if(Array.isArray(value))return value.map(v=>normalize(v,alias));
 if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,alias)]));
 if(typeof value!=='string')return value;
 for(const[id,label]of Object.entries(alias.ids))value=value.replaceAll(id,label);
 return value.replaceAll(alias.runID,'<run>');
}
const records=summaries.map(s=>evidence(s,'http.json'));assert.equal(records[0].length,records[1].length);let bodies=0,independentDefaults=0;
for(let i=0;i<records[0].length;i++){
 const left=records[0][i],right=records[1][i];assert.equal(right.label,left.label);assert.equal(right.status,left.status);
 if(!left.path.startsWith('/api/futo-backups/schedule'))continue;
 const l=normalize(left.response,aliases[0]),r=normalize(right.response,aliases[1]);
 // 新生成身份各自随机，不能直接比较三个预设；独立客户端已按实际数据库 ID 全量计算断言。
 if(['missing-identity-created','generated-identity-stable'].includes(left.label)){delete l.defaults;delete r.defaults;independentDefaults++;}else bodies++;
 assert.deepEqual(r,l,left.label);
}
assert.deepEqual(evidence(summaries[1],'observations.json'),evidence(summaries[0],'observations.json'));
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,requestsEach:records[0].length,fullHTTPBodies:bodies,randomInstallationDefaultsIndependentlyVerifiedEach:independentDefaults,independentObservations:1,unverified:['Schedule provisioning, cron execution, queue claiming and removal','Non-UTC runtime HTTP timezone variants; compiled public timezone mapping is tested separately','Concurrent identity creation and malformed legacy identity corpus beyond selected fixtures']},null,2));
