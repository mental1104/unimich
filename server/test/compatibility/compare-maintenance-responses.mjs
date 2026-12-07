/** 对照 TS/Go 维护专项 summary.json；只归一化经独立验证的管理员名、签发时钟和已有备份大小。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const [reference,candidate]=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));assert(reference.assertionsPassed&&candidate.assertionsPassed);

/** readRecords 从 summary 的私有证据目录读取原记录，不调用服务内部实现。 */
function readRecords(summary){return JSON.parse(readFileSync(resolve(summary.evidence,'http.json'),'utf8'));}

/** normalize 对 row 的完整正文作明确受限的动态值归一化；固定合成 JOSE 载荷不参与归一化。 */
function normalize(row,summary,all){const body=structuredClone(row.response);if(body===null)return body;const admin=all.find(x=>x.label==='admin-login').response.name;
 if(['login-cookie','login-body','login-after-container-restart'].includes(row.label)){assert.equal(body.username,admin);assert.equal(body.exp-body.iat,14400);body.username='<actual admin name>';body.iat='<issued>';body.exp='<issued+14400>';}
 if(/^jwt-HS(256|384|512)$/.test(row.label)){const {now}=JSON.parse(readFileSync(resolve(summary.evidence,'jwt-fixture-clock.json'),'utf8'));assert.equal(body.exp,now+3600);body.exp='<fixture clock+3600>';}
 if(row.label==='jwt-future-issued-at'){const {now}=JSON.parse(readFileSync(resolve(summary.evidence,'jwt-fixture-clock.json'),'utf8'));assert.equal(body.iat,now+3600);body.iat='<fixture clock+3600>';}
 if(body.backups){const snapshot=JSON.parse(readFileSync(resolve(summary.evidence,'preexisting-backups.json'),'utf8'));for(const item of body.backups){const file=snapshot.find(x=>x.name===item.filename);assert(file);assert.equal(item.filesize,file.filesize);item.filesize='<independently verified fixture size>';}}
 return body;
}

const allA=readRecords(reference),allB=readRecords(candidate);
/** included 只计维护/备份/维护配置入口；账号和密钥准备、清理不计为本模块接口覆盖。 */
function included(row){return row.path.startsWith('/api/admin/maintenance')||row.path.startsWith('/api/admin/database-backups')||row.label==='active-config';}
const a=allA.filter(included),b=allB.filter(included);assert.equal(a.length,b.length);let fullBodies=0;
for(let index=0;index<a.length;index++){assert.equal(a[index].label,b[index].label);assert.equal(a[index].method,b[index].method);assert.equal(a[index].path,b[index].path);assert.equal(a[index].status,b[index].status,a[index].label);assert.deepEqual(normalize(a[index],reference,allA),normalize(b[index],candidate,allB),a[index].label+' body');if(a[index].response!==null)fullBodies++;}
const framesA=JSON.parse(readFileSync(resolve(reference.evidence,'socket-frames.json'),'utf8')),framesB=JSON.parse(readFileSync(resolve(candidate.evidence,'socket-frames.json'),'utf8'));assert.equal(framesA.length,framesB.length);
// 不同 TCP 连接之间没有到达顺序保证；每个连接的完整帧与相对顺序必须分别保持一致。
const roles=[...new Set(framesA.map(frame=>frame.role))].sort();assert.deepEqual([...new Set(framesB.map(frame=>frame.role))].sort(),roles);for(const role of roles)assert.deepEqual(framesA.filter(frame=>frame.role===role),framesB.filter(frame=>frame.role===role));
console.log(JSON.stringify({referenceRun:reference.runID,candidateRun:candidate.runID,requests:a.length,fullBodies,socketFrames:framesA.length,allSelectedBodiesAndSocketFramesEqual:true,normalization:['actual admin name after login readback','native issued-at/expiry difference exactly four hours','independent synthetic JWT fixture clock','preexisting backup filesize after independent stat verification','cross-connection arrival interleaving; per-connection order preserved'],scope:'Maintenance normal/start/select/end, JWT boundaries, public/private connection status notifications and real container restart. Restore/rollback and complete error/race corpus remain open.'},null,2));
