/** 对照初始化的 HTTP 可用性和独立数据库/文件观察，不读取私有密钥恢复快照。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const summaries=process.argv.slice(2).map(path=>JSON.parse(readFileSync(resolve(path),'utf8')));
assert.equal(summaries.length,2);
for(const s of summaries){assert.equal(s.assertionsPassed,true);assert.equal(s.failed,0);assert.deepEqual(s.cleanup,{originalInstallationIdentityRestored:true,originalLedgerRestored:true,remainingBackendFixtures:0,remainingLegacyFixtures:0});}
const[left,right]=summaries.map(s=>JSON.parse(readFileSync(resolve(s.evidence,'http.json'),'utf8')));
let compared=0;
for(const row of left.filter(x=>!['first-administrator','administrator-login'].includes(x.label))){const other=right.find(x=>x.label===row.label);assert(other,row.label);assert.equal(other.status,row.status,row.label);assert.deepEqual(other.response,row.response,row.label);compared++;}
const observations=summaries.map(s=>JSON.parse(readFileSync(resolve(s.evidence,'observations.json'),'utf8')));assert.equal(observations[0].length,5);assert.deepEqual(observations[0],observations[1]);
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,referenceRequests:left.length,candidateRequests:right.length,fullHTTPBodies:compared,independentObservations:5,scope:'Native PostgreSQL migration/installation identity foundation only; not full FUTO bootstrap completion',unverified:['Valid legacy SQLite import','Scheduler/jobs/integration startup and old Restic cache handling','Simultaneous process startup, interrupted upgrade and broad historical-version corpus','Cold restoration probe must remain read-only']},null,2));
