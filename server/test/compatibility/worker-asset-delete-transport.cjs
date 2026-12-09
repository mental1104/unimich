/** 独立 Node 客户端为真实 Go 删除用例准备合成库，回读原任务及 Socket.IO MsgPack 通知。 */
const assert=require('node:assert/strict'),fs=require('node:fs');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Queue}=r('bullmq'),Redis=r('ioredis'),{setTimeout:delay}=require('node:timers/promises');
const parser=createRequire(r.resolve('@socket.io/redis-adapter'))('notepack.io');
const stateSQL=`SELECT jsonb_build_object('assets',COALESCE((SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM asset a),'[]'::jsonb),'stacks',COALESCE((SELECT jsonb_agg(to_jsonb(s) ORDER BY id) FROM stack s),'[]'::jsonb),'users',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'usage',"quotaUsageInBytes"::text,'updatedAt',to_char("updatedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),'deletedAt',"deletedAt") ORDER BY id) FROM "user"),'[]'::jsonb),'files',COALESCE((SELECT jsonb_agg(to_jsonb(f) ORDER BY id) FROM asset_file f),'[]'::jsonb),'exif',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',"assetId",'size',"fileSizeInByte"::text) ORDER BY "assetId") FROM asset_exif),'[]'::jsonb),'moves',COALESCE((SELECT jsonb_agg(to_jsonb(m) ORDER BY id) FROM move_history m),'[]'::jsonb)) AS state`;
/** main 只连接专属 loopback，订阅确认后用独立 Redis 标志放行 Go；finally 回收全部连接。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_DELETION_TRANSPORT,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const reference=JSON.parse(fs.readFileSync('/tmp/worker-asset-delete-original.json','utf8')),fixture=reference.cases.find(item=>item.name==='motion');assert(fixture);
 const pool=new Pool({connectionString:url.toString()}),queue=new Queue('backgroundTask',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379}}),subscriber=new Redis({host:'127.0.0.1',port:6379}),control=new Redis({host:'127.0.0.1',port:6379});
 const notifications=[];let notificationError;
 try{
  await pool.query(fixture.setup);
  subscriber.on('pmessageBuffer',(_pattern,channel,raw)=>{try{const packet=parser.decode(raw);assert.equal(packet[1].type,2);assert.equal(packet[1].nsp,'/');const room=packet[2].rooms[0];assert.equal(channel.toString(),'socket.io#/#'+room+'#');assert.deepEqual(packet[2].rooms,[room]);assert.deepEqual(packet[2].except,[]);notifications.push({room,event:packet[1].data[0],data:packet[1].data.slice(1)});}catch(error){notificationError=error;}});
  await subscriber.psubscribe('socket.io#/#*');await control.set('unimich-deletion-transport-ready','1');
  const deadline=Date.now()+15000;let complete=false;
  while(Date.now()<deadline){if(notificationError)throw notificationError;if(await control.get('unimich-deletion-transport-done')==='1'&&notifications.length>=fixture.steps[0].notifications.length){complete=true;break;}await delay(25);}
  assert(complete,'Go deletion transport did not finish');assert.deepEqual(notifications,fixture.steps[0].notifications);
  const actual=(await queue.getJobs(['waiting'],0,-1,true)).map(job=>{assert.equal(job.opts.attempts,1);assert.equal(job.opts.removeOnComplete,true);assert.equal(job.opts.removeOnFail??false,false);return{name:job.name,data:job.data};});
  assert.deepEqual(actual,fixture.steps[0].jobs);assert.deepEqual((await pool.query(stateSQL)).rows[0].state,fixture.steps[0].state);
  console.log(JSON.stringify({kind:'worker_asset_delete_real_transport',jobs:actual,notifications,independentDatabaseState:true,mediaTouched:false}));
 }finally{await control.quit();await subscriber.quit();await queue.close();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
