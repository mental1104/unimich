/** 共享相簿事件场景：只接收已验证隔离栈的 HTTP/Socket.IO 测试助手；队列旁路仅观察、加速本轮延迟任务和精确清理。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {writeFileSync} from 'node:fs';
import {resolve} from 'node:path';

/** runAlbumScenario 使用 context 的公开协议助手验证相簿成员通知和原worker任务。
 * context 包含已验证的 identity/base、output/runID、request/event/open、frames、本人 peers、成员及管理员凭据、资产ID/originals预期字节和原版配置。
 * realAlbumDelay 可选，为真则保持原五分钟排程并等待实际投递，否则只定向加速本轮任务。
 * 返回只含合成场景事实的证据；请求、事件、原worker或定向清理失败则拒绝。不会修改其他相簿/任务或实际邮件收件人。
 */
export async function runAlbumScenario(context){
 const {identity,base,output,runID,request,event,open,frames,peers,a,b,bToken,bSocket,adminToken,assetIDs,originals,original,realAlbumDelay=false}=context;
 assert.equal(original.notifications.smtp.enabled,false,'Fixture requires disabled SMTP');
 const albums=[],snapshots=[];let failure,result;
 /** queue 仅操作本轮已由HTTP创建的 albums；action 为 snapshot/promote/cleanup，recipient 为本轮成员。
  * 返回真实BullMQ任务的选定字段；promote只加速本轮已核验的五分钟延迟任务，不替代实际worker完成证据。
  */
 function queue(action,recipient=b.id){
  const program=String.raw`const assert=require('node:assert/strict'),fs=require('node:fs'),{Queue}=require('/usr/src/app/server/node_modules/bullmq');
  // 只按调用方已创建的相簿UUID过滤，不清空队列，不完成或移除其他任务。
  (async()=>{const v=JSON.parse(fs.readFileSync(0,'utf8'));for(const id of [...v.albums,v.recipient])assert.match(id,/^[a-f0-9-]{36}$/i);assert(['snapshot','promote','cleanup'].includes(v.action));
  const q=new Queue('notifications',{connection:{host:process.env.REDIS_HOSTNAME||'redis',port:Number(process.env.REDIS_PORT||6379),username:process.env.REDIS_USERNAME||undefined,password:process.env.REDIS_PASSWORD||undefined,db:Number(process.env.REDIS_DBINDEX||0)},prefix:'immich_bull',skipMetasUpdate:true});
  try{const jobs=(await q.getJobs(['waiting','delayed','active','failed','completed'],0,-1,true)).filter(j=>v.albums.includes(j.data.id)&&['NotifyAlbumInvite','NotifyAlbumUpdate'].includes(j.name));const rows=[];
  for(const job of jobs){const state=await job.getState();rows.push({id:job.id,name:job.name,data:job.data,timestamp:job.timestamp,delay:job.delay,options:{jobId:job.opts.jobId,delay:job.opts.delay},state});if(v.action==='cleanup'&&state!=='active')await job.remove();}
  if(v.action==='promote'){assert.equal(v.albums.length,1);const job=await q.getJob(v.albums[0]+'/'+v.recipient);assert(job);assert.equal(job.name,'NotifyAlbumUpdate');assert.equal(job.data.id,v.albums[0]);assert.equal(job.data.recipientId,v.recipient);assert.equal(await job.getState(),'delayed');assert.equal(job.opts.delay,300000);await job.promote();}
  console.log(JSON.stringify(rows));}finally{await q.close();}})().catch(error=>{console.error(error.message);process.exitCode=1;});`;
  return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify({action,albums,recipient}),encoding:'utf8',timeout:15000}));
 }
 /** notification 等待本轮 albumId/type 的原worker事件，并用成员自己的HTTP通知列表完整回读核验。
  * pending 是操作前登记的Promise；返回与持久化一致的事件正文。
  */
 async function notification(pending){const value=await pending;const rows=(await request('album-event-notification-read','GET','/api/notifications',200,undefined,bToken)).body;assert.deepEqual(rows.find(row=>row.id===value.id),value);return value;}
 /** notificationAlbum 仅解析事件筛选所需的相簿ID；原事件和HTTP存值保留原字符串/对象类型，不替服务端归一化。
  * value 是已收到的通知正文；损坏的JSON应直接暴露为测试失败。
  */
 function notificationAlbum(value){const data=typeof value.data==='string'?JSON.parse(value.data):value.data;return data?.albumId;}
 /** changed 预订本人及成员连接后执行 method/path/body；member 决定该步骤成员是否仍在相簿。
  * 返回实际HTTP正文，任何应到而未到的事件或错误相簿ID均失败。
  */
 async function changed(label,method,path,body,member=true){const pending=Promise.all([...peers,...(member?[bSocket]:[])].map(peer=>event(peer,'on_album_update',id=>id===albums[0])));const value=(await request(label,method,path,200,body,a.accessToken)).body;for(const id of await pending)assert.equal(id,albums[0]);return value;}
 try{
  // 只关闭本轮合成账号的邮件偏好；本地通知仍由原worker实际产生。
  for(const [token,label]of [[a.accessToken,'a'],[bToken,'b']])await request('album-event-mail-preference-'+label,'PATCH','/api/users/me/preferences',200,{emailNotifications:{enabled:false}},token);
  const outsider=open('admin-album-outsider',{Authorization:'Bearer '+adminToken});const ready=event(outsider,'on_server_version');outsider.connect();await ready;
  const name=runID+'-shared-album';
  const invited=event(bSocket,'on_notification',value=>value.type==='AlbumInvite'&&value.description?.includes(name));
  const album=(await request('album-event-create','POST','/api/albums',201,{albumName:name,albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken)).body;albums.push(album.id);await notification(invited);
  await request('album-event-outsider-denied','GET','/api/albums/'+album.id,400,undefined,adminToken);
  const path='/api/albums/'+album.id;
  await changed('album-event-add','PUT',path+'/assets',{ids:[assetIDs[0]]});
  const first=queue('snapshot').find(row=>row.name==='NotifyAlbumUpdate');assert(first);assert.equal(first.state,'delayed');assert.equal(first.id,album.id+'/'+b.id);assert.equal(first.data.delay,300000);assert.equal(first.options.delay,300000);snapshots.push({step:'first-add',job:first});
  const beforeDuplicate=frames.filter(frame=>frame.event==='on_album_update').length;
  await request('album-event-duplicate','PUT',path+'/assets',200,{ids:[assetIDs[0]]},a.accessToken);await new Promise(resolve=>setTimeout(resolve,100));assert.equal(frames.filter(frame=>frame.event==='on_album_update').length,beforeDuplicate);assert.equal(queue('snapshot').find(row=>row.id===first.id).timestamp,first.timestamp);
  await changed('album-event-second-add','PUT',path+'/assets',{ids:[assetIDs[1]]});
  const replaced=queue('snapshot').find(row=>row.id===first.id);assert(replaced.timestamp>first.timestamp);assert.equal(replaced.options.delay,300000);snapshots.push({step:'replacement-add',job:replaced});
  await changed('album-event-remove','DELETE',path+'/assets',{ids:[assetIDs[0]]});assert.equal(queue('snapshot').find(row=>row.id===first.id).timestamp,replaced.timestamp);
  assert(!frames.some(frame=>frame.event==='on_notification'&&frame.args[0].type==='AlbumUpdate'&&notificationAlbum(frame.args[0])===album.id));
  const queuedAt=replaced.timestamp,notBefore=queuedAt+300000;let deliveredAt;
  // 在事件回调时记录本地到达时间，不能用后续HTTP读取耗时掩盖过早投递。
  const updated=event(bSocket,'on_notification',value=>{if(value.type!=='AlbumUpdate'||notificationAlbum(value)!==album.id)return false;deliveredAt=Date.now();return true;},realAlbumDelay?360000:15000);
  writeFileSync(resolve(output,'album-delay-progress.json'),JSON.stringify({phase:realAlbumDelay?'waiting-real-delay':'promoting-owned-job',apiImage:identity.api,queuedAt,notBefore},null,2));
  if(!realAlbumDelay)queue('promote');
  const updateNotification=await notification(updated);
  if(realAlbumDelay){assert(deliveredAt>=notBefore,'Album notification arrived before its configured delay');assert(Date.parse(updateNotification.createdAt)>=notBefore-1,'Worker notification was created before its due time');assert(peers.every(peer=>peer.connected)&&bSocket.connected,'Long-lived fixture connections were lost');}
  const timing={queuedAt,notBefore,deliveredAt,elapsedMs:deliveredAt-queuedAt,notificationCreatedAt:updateNotification.createdAt,fixturePromoted:!realAlbumDelay};
  writeFileSync(resolve(output,'album-delay-progress.json'),JSON.stringify({phase:'delivered',apiImage:identity.api,...timing},null,2));
  const beforeMemberRemoval=frames.filter(frame=>frame.event==='on_album_update').length;
  await request('album-event-remove-member','DELETE',path+'/user/'+b.id,204,undefined,a.accessToken);
  await request('album-event-removed-read-denied','GET',path,400,undefined,bToken);
  assert.equal(frames.filter(frame=>frame.event==='on_album_update').length,beforeMemberRemoval);
  const memberBefore=frames.filter(frame=>frame.role.startsWith('b')&&frame.event==='on_album_update').length;
  await changed('album-event-bulk-after-removal','PUT','/api/albums/assets',{albumIds:[album.id],assetIds:[assetIDs[0]]},false);
  await new Promise(resolve=>setTimeout(resolve,100));assert.equal(frames.filter(frame=>frame.role.startsWith('b')&&frame.event==='on_album_update').length,memberBefore);assert(!queue('snapshot').some(row=>row.name==='NotifyAlbumUpdate'&&['delayed','active','waiting'].includes(row.state)));
  const reinvited=event(bSocket,'on_notification',value=>value.type==='AlbumInvite'&&notificationAlbum(value)===album.id);
  await request('album-event-reinvite','PUT',path+'/users',200,{albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken);await notification(reinvited);
  const beforeNoop=frames.filter(frame=>['on_album_update','on_notification'].includes(frame.event)).length;
  await request('album-event-existing-member','PUT',path+'/users',200,{albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken);
  await request('album-event-rename-no-refresh','PATCH',path,200,{albumName:name+'-renamed'},a.accessToken);
  await request('album-event-delete-no-refresh','DELETE',path,204,undefined,a.accessToken);await new Promise(resolve=>setTimeout(resolve,100));assert.equal(frames.filter(frame=>['on_album_update','on_notification'].includes(frame.event)).length,beforeNoop);
  assert(!frames.some(frame=>frame.role==='admin-album-outsider'&&['on_album_update','on_notification'].includes(frame.event)));
  for(const role of ['a-cookie','a-legacy','a-session','a-api-key','a-reconnected'])assert.equal(frames.filter(frame=>frame.role===role&&frame.event==='on_album_update').length,4);
  // 相簿及成员关系删改不应影响原片；实际重新下载两份合成源文件逐字节核验。
  for(const source of originals){const response=await fetch(base+'/api/assets/'+source.id+'/original',{headers:{Authorization:'Bearer '+a.accessToken},signal:AbortSignal.timeout(10000)});assert.equal(response.status,200);assert(Buffer.from(await response.arrayBuffer()).equals(source.bytes));}
  writeFileSync(resolve(output,'album-events.json'),JSON.stringify({albumID:album.id,snapshots,delayedJobPromotedByFixture:!realAlbumDelay,actualFiveMinuteWallClockNotVerified:!realAlbumDelay,timing},null,2));
  result={kind:'Shared album recipient events and original worker notifications',ownerConnections:5,ownerEventsEach:4,removedMemberGetsNoFurtherUpdates:true,outsiderReceivesNothing:true,duplicateDoesNotNotifyOrResetDelay:true,additionResetsFiveMinuteDelay:true,removalDoesNotResetDelay:true,inviteAndReinviteWorkerNotifications:true,promotedUpdateWorkerNotification:!realAlbumDelay,realDelayWorkerNotification:realAlbumDelay,notificationHTTPReadbackEqual:true,originalBytesPreserved:true,delayWas300000:true,actualFiveMinuteWallClockNotVerified:!realAlbumDelay,timing};
 }catch(error){failure=error;}
 finally{if(albums.length){try{const deadline=Date.now()+10000;while(queue('cleanup').some(row=>row.state==='active')){assert(Date.now()<deadline,'Owned album notification cleanup timed out');await new Promise(resolve=>setTimeout(resolve,100));}}catch(error){failure??=error;}}}
 if(failure)throw failure;return result;
}
