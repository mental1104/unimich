/** 比较管理员文件浏览的真实正文；容器根目录只比较协议外壳，因 TS 与 Go 镜像内容本就不同。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const summaries=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));assert.equal(summaries.length,2);
for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.failed,0);assert.deepEqual(s.cleanup,{syntheticDirectoryRemoved:true,remainingUsers:0,remainingKeys:0});}
/** evidence 只读取公开测试记录和独立文件观察，不访问环境或认证文件。 */
function evidence(s,file){return JSON.parse(readFileSync(resolve(s.evidence,file),'utf8'));}
/** normalize 替换本次随机目录名，保留数组顺序、Unicode、重复斜杠和错误明细。 */
function normalize(v,run){if(Array.isArray(v))return v.map(x=>normalize(x,run));if(v&&typeof v==='object')return Object.fromEntries(Object.entries(v).map(([k,x])=>[k,normalize(x,run)]));return typeof v==='string'?v.replaceAll(run,'<run>'):v;}
const records=summaries.map(s=>evidence(s,'http.json'));assert.equal(records[0].length,records[1].length);let bodies=0,rootShapes=0;
for(let i=0;i<records[0].length;i++){
 const l=records[0][i],r=records[1][i];assert.equal(r.label,l.label);assert.equal(r.status,l.status);if(!l.path.startsWith('/api/futo-backups/fs'))continue;
 const left=normalize(l.response,summaries[0].runID),right=normalize(r.response,summaries[1].runID);
 if(['default-root','unrecognized-bracket-query'].includes(l.label)){delete left.items;delete right.items;rootShapes++;}else bodies++;
 assert.deepEqual(right,left,l.label);
}
assert.deepEqual(evidence(summaries[1],'observations.json'),evidence(summaries[0],'observations.json'));
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,requestsEach:records[0].length,fullHTTPBodies:bodies,rootDirectoryShapesOnly:rootShapes,independentFileObservations:1,unverified:['Permission failures under non-root containers and concurrent directory replacement','Full invalid UTF-8 query/filename corpus beyond one controlled filename','Default container root contents intentionally differ between TS and scratch Go images']},null,2));
