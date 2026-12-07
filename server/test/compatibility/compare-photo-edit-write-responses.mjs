/** 比较原版/Go写入专项的错误正文、生成文件字节、最终报告及模型实际输入摘要；不把轮询次数/随机ID/任务调度时刻当固定契约。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
const paths=process.argv.slice(2);assert.equal(paths.length,2);assert(paths.every(v=>v.startsWith('/')));
const runs=paths.map(path=>({path,summary:JSON.parse(fs.readFileSync(path+'/summary.json')),records:JSON.parse(fs.readFileSync(path+'/http.json')),proof:JSON.parse(fs.readFileSync(path+'/workflow-proof.json'))}));
for(const run of runs)assert(run.summary.passed&&run.summary.cleanup.ownedRowsUsersFilesRemoved&&run.summary.cleanup.environmentRestored);
const failures=runs[0].records.filter(v=>v.status>=400);
for(const source of failures){const candidate=runs[1].records.find(v=>v.label===source.label);assert(candidate,source.label);assert.equal(candidate.status,source.status,source.label);assert.deepEqual(candidate.value,source.value,source.label);}
assert(failures.length>=15,'Incomplete error-boundary reference');
for(const source of runs[0].records.filter(v=>v.label.startsWith('filename-'))){const candidate=runs[1].records.find(v=>v.label===source.label);assert.equal(candidate?.value.filename,source.value.filename,source.label);assert.equal(candidate?.value.extension,source.value.extension,source.label);}
for(const source of runs[0].records.filter(v=>v.label.startsWith('generated-')||v.label==='upload-original-bytes'||v.label==='download-below-limit')){const candidate=runs[1].records.find(v=>v.label===source.label);assert.equal(candidate?.status,source.status,source.label);assert.equal(candidate.sha256,source.sha256,source.label);}
/** finalReports 只移除服务端分配的ID和时间之外的封套，报告本身所有字段和值必须完全一致。 */
function finalReports(run){const values=[];for(const record of run.records){if(record.label==='poll-ready'&&record.value.state==='ready'&&!record.value.analyzing){values.push(record.value.report);}}return values;}
assert.deepEqual(finalReports(runs[1]),finalReports(runs[0]),'Complete final report values differed');
assert.deepEqual(runs[1].proof.wire,runs[0].proof.wire,'Actual model input image digests differed');
const boundaries=runs.every(run=>run.proof.multipartBracketAndLimitBoundaries&&run.proof.serialQueueObservedWhileActive&&run.proof.threeConcurrentRetriesDidNotDuplicate&&run.proof.allWorkbenchFilesBelongToExpectedVersions);
assert(boundaries,'Missing real multipart or concurrency proof');assert.equal(runs[1].proof.rejectedWritesWithoutNewRows,runs[0].proof.rejectedWritesWithoutNewRows);
const restarts=runs.map(run=>JSON.parse(fs.readFileSync(run.path+'/restart-proof.json')));
for(let index=0;index<restarts.length;index++){const proof=restarts[index];assert.equal(proof.realProcessInterruption.signal,'SIGKILL');assert.equal(proof.realProcessInterruption.exitCode,137);assert.equal(proof.realProcessInterruption.image,runs[index].summary.apiImage);assert.notEqual(proof.newContainerID,proof.realProcessInterruption.containerID);assert(proof.workerContainerUnchanged&&proof.allPriorFileBytesPreserved&&proof.originalUnchanged&&proof.noAutomaticModelCalls&&proof.explicitRetryCompletedBothKinds&&proof.preservedUploadedBytes);assert(runs[index].proof.realAPIInterruptionAndExplicitRetry);}
assert.deepEqual(restarts[1].storedRowsAfterInterruption,restarts[0].storedRowsAfterInterruption,'Durable version state after actual interruption differed');
const comparison={passed:true,errorResponsesEach:failures.length,exactGeneratedFilesEach:5,originalUploadBytesCompared:true,largeUploadBytesCompared:true,filenamesCompared:runs[0].records.filter(v=>v.label.startsWith('filename-')).length,completeReportsEach:finalReports(runs[0]).length,modelInputHashesCompared:true,serialQueueWhileModelActive:true,threeConcurrentRetriesDidNotDuplicate:true,rejectedWritesWithoutNewRowsEach:runs[0].proof.rejectedWritesWithoutNewRows,actualSIGKILLAndRestart:true,interruptedVersionStatesCompared:true,priorFileBytesPreserved:true,explicitRetryCompletedBothKinds:true,workerContainerUnchanged:true,modelProvider:'offline synthetic JSON-RPC fixture',realProviderAccepted:false};
fs.writeFileSync(paths[1]+'/comparison.json',JSON.stringify(comparison,null,2)+'\n');console.log(JSON.stringify(comparison));
