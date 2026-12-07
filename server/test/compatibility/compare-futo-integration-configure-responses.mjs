/** 对照两栈集成配置 HTTP、原零参数事件名和独立持久化/文件观察；只替换已登记合成身份。 */
import assert from'node:assert/strict';
import{readFileSync}from'node:fs';
import{resolve}from'node:path';
const summaries=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));assert.equal(summaries.length,2);
for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.failed,0);assert.deepEqual(s.cleanup,{remainingFixtures:0,remainingUsers:0,remainingLibraries:0,remainingKeys:0,configurationUnchanged:true,syntheticDirectoryRemoved:true});}
/** evidence 读取 summary 对应的脱敏 file，不读取安装密钥或登录配置。 */
function evidence(summary,file){return JSON.parse(readFileSync(resolve(summary.evidence,file),'utf8'));}
const aliases=summaries.map(s=>evidence(s,'aliases.json'));
/** normalize 仅替换已验证 ID 与运行名，保留数组顺序、null/缺失和原事件名内的 JSON 字节顺序。 */
function normalize(value,alias){if(Array.isArray(value))return value.map(v=>normalize(v,alias));if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,alias)]));if(typeof value!=='string')return value;for(const[id,label]of Object.entries(alias.ids))value=value.replaceAll(id,label);return value.replaceAll(alias.runID,'<run>');}
const records=summaries.map(s=>evidence(s,'http.json'));assert.equal(records[0].length,records[1].length);let bodies=0;
for(let i=0;i<records[0].length;i++){const a=records[0][i],b=records[1][i];assert.equal(b.label,a.label);assert.equal(b.method,a.method);assert.equal(b.status,a.status);if(a.path.startsWith('/api/futo-backups/')){assert.deepEqual(normalize(b.response,aliases[1]),normalize(a.response,aliases[0]),a.label);bodies++;}}
const frames=summaries.map(s=>evidence(s,'frames.json'));let events=0;
for(const label of ['admin-one','admin-two']){const selected=frames.map(rows=>rows.filter(r=>r.label===label&&/^\{"type":"(?:Integration|Repository|Schedule)/.test(r.name)));assert(selected[0].length>0);assert.deepEqual(normalize(selected[1],aliases[1]),normalize(selected[0],aliases[0]),'exact event names '+label);events+=selected[0].length;}
assert.deepEqual(evidence(summaries[0],'observations.json'),evidence(summaries[1],'observations.json'));
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,requestsEach:records[0].length,fullHTTPBodies:bodies,exactSocketIOEventNames:events,independentObservationsMatched:true,unverified:['Maintenance rollback execution','Concurrent configuration races, every storage/tool failure boundary and cloud provisioning','Performance and client/device acceptance']},null,2));
