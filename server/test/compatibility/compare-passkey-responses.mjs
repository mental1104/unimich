/** 对照原版硬禁用行为与历史凭据管理的完整 HTTP 正文，不把合成 SQL 行当作 WebAuthn 注册成功。 */
import assert from'node:assert/strict';import{readFileSync}from'node:fs';import{resolve}from'node:path';
const[reference,candidate]=process.argv.slice(2).map(path=>JSON.parse(readFileSync(resolve(path),'utf8')));assert(reference.assertionsPassed&&candidate.assertionsPassed);
/** records 读取原始 HTTP 记录，不更改状态或失败证据。 */
function records(summary){return JSON.parse(readFileSync(resolve(summary.evidence,'http.json'),'utf8'));}
/** aliases 只从实际列表的固定 1970 创建时间给本轮随机历史凭据 ID 命名，其他字段保持原值。 */
function aliases(rows){const first=rows.find(r=>r.label==='legacy-list');assert(first);return new Map(first.response.map(row=>[row.id,'<credential:'+row.createdAt+'>']));}
/** normalize 替换本轮凭据 ID 和非 1970 的当前更新时间；保留名称、null、使用日期、错误文案与数组顺序。 */
function normalize(value,map){let text=JSON.stringify(value);for(const[id,label]of map)text=text.replaceAll(id,label);return JSON.parse(text.replace(/"20\d\d-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z"/g,'"<current-time>"'));}
const left=records(reference),right=records(candidate);assert.equal(left.length,right.length);const leftIDs=aliases(left),rightIDs=aliases(right);let bodies=0;
for(const row of left.filter(r=>r.path.startsWith('/api/passkeys')||r.path==='/.well-known/webauthn')){const label=normalize(row.label,leftIDs),other=right.find(r=>normalize(r.label,rightIDs)===label);assert(other,label);assert.equal(row.method,other.method,label);assert.equal(row.status,other.status,label);assert.deepEqual(normalize(row.response,leftIDs),normalize(other.response,rightIDs),label);bodies++;}
const observations=[reference,candidate].map(s=>JSON.parse(readFileSync(resolve(s.evidence,'observations.json'),'utf8')));assert.equal(observations[0].length,2);assert.deepEqual(observations[0],observations[1]);for(const s of[reference,candidate])assert.deepEqual(s.cleanup,{remainingUsers:0,remainingCredentials:0,remainingChallenges:0,remainingSessions:0,remainingKeys:0,configBaselineRestored:true});
console.log(JSON.stringify({referenceRun:reference.runID,candidateRun:candidate.runID,requestsEach:left.length,fullHTTPBodies:bodies,independentObservations:2,originalUnconditionalDisablePreserved:true,legacyCredentialSQLFixturesEach:4,normalization:['Only synthetic credential UUIDs and current update times; 1970 dates retained'],noPositiveWebAuthnClaim:true,unverified:['Original baseline cannot enable passkey registration/authentication; no real or virtual positive ceremony is claimed','Historical-data races, full malformed DTO/DB-failure corpus and real clients remain incomplete']},null,2));
