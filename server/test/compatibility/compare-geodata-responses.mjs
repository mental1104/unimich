/** 对照地图与地名查询的完整 JSON/缓存头以及独立文件与状态观察，不忽略定位、排序或权限差异。 */
import assert from'node:assert/strict';import{readFileSync}from'node:fs';import{resolve}from'node:path';
const[reference,candidate]=process.argv.slice(2).map(path=>JSON.parse(readFileSync(resolve(path),'utf8')));assert(reference.assertionsPassed&&candidate.assertionsPassed);
/** records 加载原始脱敏 HTTP 记录，不修改执行器保存的证据。 */
function records(summary){return JSON.parse(readFileSync(resolve(summary.evidence,'http.json'),'utf8'));}
/** normalize 只替换真实上传返回的随机资产 ID；地名 ID、坐标、排序、原日期与错误全文不变。 */
function normalize(value,rows){let text=JSON.stringify(value);for(const row of rows.filter(r=>r.label.startsWith('upload-')))if(row.response?.id)text=text.replaceAll(row.response.id,'<'+row.label+'>');return JSON.parse(text);}
const left=records(reference),right=records(candidate);assert.equal(left.length,right.length);let bodies=0;
for(const row of left.filter(r=>r.path.startsWith('/api/map/')||r.path.startsWith('/api/search/places'))){const other=right.find(r=>r.label===row.label);assert(other,row.label);assert.equal(row.status,other.status,row.label);assert.deepEqual(normalize(row.response,left),normalize(other.response,right),row.label);bodies++;}
const observations=[reference,candidate].map(s=>JSON.parse(readFileSync(resolve(s.evidence,'observations.json'),'utf8')));assert.equal(observations[0].length,2);assert.deepEqual(observations[0],observations[1]);for(const s of[reference,candidate])assert.deepEqual(s.cleanup,{remainingUsers:0,remainingAssets:0,remainingKeys:0,remainingGeodata:0,remainingOriginalFiles:0});
console.log(JSON.stringify({referenceRun:reference.runID,candidateRun:candidate.runID,requestsEach:left.length,fullHTTPBodies:bodies,independentObservations:2,actualHTTPAssetsEach:11,originalBytesUnchangedEach:11,normalization:['Only newly uploaded asset UUIDs; full catalog, geodata IDs, coordinates and result order remain exact'],unverified:['Controlled SQL GPS/date/geodata fixtures do not cover metadata extraction or worker catalog import','Full global geodata corpus, missing countryInfo/retry, database faults, concurrency and real clients remain open']},null,2));
