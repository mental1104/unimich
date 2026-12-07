/** 对照两端 FUTO 配置完整正文；随机账号/密钥创建响应不作为配置正文相等依据。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const summaries=process.argv.slice(2).map(path=>JSON.parse(readFileSync(resolve(path),'utf8')));
assert.equal(summaries.length,2);
for(const summary of summaries){assert.equal(summary.assertionsPassed,true);assert.equal(summary.failed,0);assert.deepEqual(summary.cleanup,{remainingUsers:0,remainingRepositoryFixtures:0,remainingBackendFixtures:0,originalConfigRestored:true});}
const [left,right]=summaries.map(s=>JSON.parse(readFileSync(resolve(s.evidence,'http.json'),'utf8')));
assert.equal(left.length,right.length);
let bodies=0;
for(const row of left.filter(r=>r.path==='/api/futo-backups/config')){
 const other=right.find(r=>r.label===row.label);assert(other,row.label);
 assert.equal(other.method,row.method,row.label);assert.equal(other.status,row.status,row.label);
 assert.deepEqual(other.response,row.response,row.label);bodies++;
}
const observations=summaries.map(s=>JSON.parse(readFileSync(resolve(s.evidence,'observations.json'),'utf8')));
assert.equal(observations[0].length,1);assert.deepEqual(observations[0],observations[1]);
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,requestsEach:left.length,fullHTTPBodies:bodies,independentObservations:1,normalization:[],unverified:['Native fresh-install FUTO bootstrap and legacy SQLite migration','Real cloud topology and provider account integration','Restic job bandwidth application, live reconfiguration, concurrent writes and real clients']},null,2));
