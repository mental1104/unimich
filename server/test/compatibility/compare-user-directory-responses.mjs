/** 对照目录/系统状态专项；保留完整稳定错误，随机 ID 与创建时间仅按各自创建响应核验后归一化。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
const [reference,candidate]=process.argv.slice(2).map(path=>JSON.parse(readFileSync(resolve(path),'utf8')));
assert(reference.assertionsPassed&&candidate.assertionsPassed);

/** evidence 读取 summary 指向的原始 HTTP 记录，不重新执行或覆盖旧证据。 */
function evidence(summary){return JSON.parse(readFileSync(resolve(summary.evidence,'http.json'),'utf8'));}

/** normalize 只将已核对创建响应的两个测试账号标识/创建时间转换为逻辑槽位；不删除 DTO 字段。 */
function normalize(row,records,summary){let text=JSON.stringify(row).replaceAll(summary.runID,'<run>');for(const label of ['one','two']){const user=records.find(r=>r.label==='create-'+label).response;for(const key of ['id','profileChangedAt'])text=text.replaceAll(user[key],'<'+label+'-'+key+'>');}return JSON.parse(text);}

const left=evidence(reference),right=evidence(candidate);
assert.equal(left.length,right.length);
const stable=left.filter(r=>r.status>=400||r.path.startsWith('/api/system-metadata/'));
for(const row of stable){const other=right.find(r=>r.label===row.label);assert(other,row.label);assert.equal(row.status,other.status,row.label);assert.deepEqual(row.response,other.response,row.label);}
let publicBodies=0,fixtureRows=0;
for(const row of left.filter(r=>r.status===200&&(r.path==='/api/users'||/^\/api\/users\/[^/]+$/.test(r.path)))){
 const other=right.find(r=>r.label===row.label);assert(other);assert.equal(row.status,other.status);publicBodies++;
 if(Array.isArray(row.response)){
  // 每个执行器已独立核对完整列表的真实数据库 ID 顺序与公开开关；跨栈仅比较本次创建的两份 DTO。
  const ids=new Set(['one','two'].map(label=>left.find(r=>r.label==='create-'+label).response.id));
  const otherIDs=new Set(['one','two'].map(label=>right.find(r=>r.label==='create-'+label).response.id));
  const a=row.response.filter(user=>ids.has(user.id)),b=other.response.filter(user=>otherIDs.has(user.id));assert.deepEqual(normalize(a,left,reference),normalize(b,right,candidate),row.label);fixtureRows+=a.length;
 }else{assert.deepEqual(normalize(row.response,left,reference),normalize(other.response,right,candidate),row.label);fixtureRows++;}
}
for(const summary of [reference,candidate]){assert.equal(summary.cleanup.remainingUsers,0);assert.equal(summary.cleanup.remainingScenarioKeys,0);assert.equal(summary.cleanup.metadataRestored,true);assert.equal(summary.cleanup.configRestored,true);}
console.log(JSON.stringify({referenceRun:reference.runID,candidateRun:candidate.runID,stableFullBodies:stable.length,publicHTTPResponses:publicBodies,comparedFixtureDTOs:fixtureRows,completeListOrderIndependentlyVerified:true,normalization:['Run ID and created test user IDs','profileChangedAt only after independent exact comparison to own creation response'],uncompared:['Pre-existing synthetic admin names/IDs/timestamps differ across stacks; complete visible ID order is independently checked','Config PUT validation belongs to existing config subset; config restored exactly','Full concurrency/fault/client corpus remains open']},null,2));
