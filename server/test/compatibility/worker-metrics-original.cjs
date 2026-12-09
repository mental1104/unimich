/** 在冻结 worker 的真实 telemetry/Prometheus 导出器中记录 RAW 两次成功及一次错误，固定 job 指标参考。 */
const {createRequire}=require('node:module');
const r=createRequire('/usr/src/app/server/package.json');
const {MetricService}=r('nestjs-otel');
const {TelemetryService}=r('./dist/services/telemetry.service.js');
const {MetricGroupRepository,bootstrapTelemetry,teardownTelemetry}=r('./dist/repositories/telemetry.repository.js');
const {setTimeout:delay}=require('node:timers/promises');
/** main 只初始化独立指标端口，不构造 Nest 应用或连接生产数据库/Redis。 */
async function main(){
 bootstrapTelemetry(18082);
 try{
  const service=Object.create(TelemetryService.prototype);
  Object.defineProperty(service,'telemetryRepository',{value:{jobs:new MetricGroupRepository(new MetricService()).configure({enabled:true})}});
  const job={name:'AssetStackNikonPair',data:{assetId:'synthetic',ownerId:'synthetic'}};
  for(let index=0;index<2;index++){service.onJobStart('nikonPairing',job);service.onJobSuccess({job,response:'success'});service.onJobComplete('nikonPairing',job);}
  service.onJobStart('nikonPairing',job);service.onJobError({job,error:new Error('synthetic')});service.onJobComplete('nikonPairing',job);
  let response;
  for(let attempt=0;attempt<40;attempt++){try{response=await fetch('http://127.0.0.1:18082/metrics');break;}catch{await delay(50);}}
  if(!response?.ok)throw new Error('Original metric exporter unavailable');
  const text=await response.text();const rows=text.split('\n').filter(row=>row.startsWith('immich_jobs_asset_stack_nikon_pair_')||row.startsWith('immich_queues_nikon_pairing_active'));
  if(rows.length!==3)throw new Error('Incomplete original RAW job metrics');
  console.log(JSON.stringify({kind:'original_raw_job_metrics',rows}));
 }finally{await teardownTelemetry();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
