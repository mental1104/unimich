/** 对照两次已成功的备份文件 HTTP 证据；参数为 TS/Go summary.json，输出完整正文/文件头/字节摘要比较结果。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const [reference,candidate]=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));
assert(reference.assertionsPassed&&candidate.assertionsPassed);

/** normalize 仅替换本次生成的 runID，保留目录顺序、错误明细、文件内容摘要及公开头的全部其他值。 */
function normalize(value,summary){
 const result=JSON.parse(JSON.stringify(value).replaceAll(summary.runID,'<run>'));
 // 两个隔离数据库的自动备份大小自然不同；只在逐项与独立 stat 快照一致后归一化已有文件大小。
 if(result?.backups){const snapshot=JSON.parse(readFileSync(resolve(summary.evidence,'preexisting-backups.json')));for(const file of result.backups){const known=snapshot.find(f=>f.name===file.filename);if(known){assert.equal(file.filesize,known.filesize);file.filesize='<independently verified fixture size>';}}}
 return result;
}

/** records 加载 summary 指向的原始请求，只挑选本模块路径，不将账号准备等其他 API 计入对照。 */
function records(summary){return JSON.parse(readFileSync(resolve(summary.evidence,'http.json'),'utf8')).filter(r=>r.path.startsWith('/api/admin/database-backups'));}

const left=records(reference),right=records(candidate);assert.equal(right.length,left.length);let fullBodies=0,fileResponses=0;
for(let index=0;index<left.length;index++){
 const a=left[index],b=right[index];assert.equal(a.label,b.label);assert.equal(a.method,b.method);assert.equal(a.status,b.status,a.label);
 assert.deepEqual(normalize(a.response,reference),normalize(b.response,candidate),a.label+' body');
 assert.deepEqual(normalize(a.headers,reference),normalize(b.headers,candidate),a.label+' headers');
 assert.equal(a.sha256,b.sha256,a.label+' bytes');if(a.response===null)assert.equal(a.bytes,b.bytes,a.label+' length');
 if(a.response!==null)fullBodies++;else if(a.method==='GET'||a.method==='HEAD')fileResponses++;
}
assert.deepEqual(JSON.parse(readFileSync(resolve(reference.evidence,'own-list.json'))),JSON.parse(readFileSync(resolve(candidate.evidence,'own-list.json'))));
console.log(JSON.stringify({referenceRun:reference.runID,candidateRun:candidate.runID,requests:left.length,fullBodies,fileResponses,allBodiesHeadersAndByteDigestsEqual:true,normalization:['generated runID','preexisting automatic backup filesize after independent stat verification'],scope:'Original directory and backup file protocol; maintenance and additional mixed sorting cases remain separate'},null,2));
