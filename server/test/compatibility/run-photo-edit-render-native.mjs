/** 在离线候选镜像核验原生渲染/标注；参数为原版参照目录、候选镜像、已构建ELF绝对路径和全新证据目录。只处理合成工件，不计作HTTP通过。 */
import assert from'node:assert/strict';
import{execFileSync,spawnSync}from'node:child_process';
import{createHash}from'node:crypto';
import{chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync}from'node:fs';
import{resolve}from'node:path';
const[goldensArg,imageArg,binaryArg,outputArg]=process.argv.slice(2);
assert(imageArg&&[goldensArg,binaryArg,outputArg].every(value=>value?.startsWith('/')),'Explicit image and absolute artifact paths required');
const goldens=resolve(goldensArg),binary=resolve(binaryArg),output=resolve(outputArg);
assert(!existsSync(output)&&!output.startsWith(goldens+'/'),'Fresh separate output required');
const manifest=JSON.parse(readFileSync(resolve(goldens,'manifest.json')));
assert.equal(manifest.kind,'original_photo_edit_render_artifacts');
assert(readFileSync(binary).subarray(0,4).equals(Buffer.from([127,69,76,70])),'Native ELF required');
mkdirSync(output,{recursive:true,mode:0o700});chmodSync(output,0o700);mkdirSync(resolve(output,'files'));mkdirSync(resolve(output,'logs'));
const image=JSON.parse(execFileSync('docker',['image','inspect',imageArg]))[0].Id;
/** 返回只读bytes的SHA-256，用于核验输入未变，不处理个人文件。 */
function hash(bytes){return createHash('sha256').update(bytes).digest('hex');}
// 回读镜像内的实际ELF；不使用临时挂载工具冒充已打包的运行能力。
const container=execFileSync('docker',['create','--network','none','--read-only','--entrypoint','/usr/local/bin/unimich-photo-edit-image',image,'inspect','/unused'],{encoding:'utf8'}).trim();
assert(/^[a-f0-9]{64}$/.test(container));
try{execFileSync('docker',['cp',container+':/usr/local/bin/unimich-photo-edit-image',resolve(output,'candidate-binary')]);}finally{execFileSync('docker',['rm',container]);}
assert.equal(hash(readFileSync(resolve(output,'candidate-binary'))),hash(readFileSync(binary)),'Packaged ELF differs from built artifact');
for(const input of manifest.inputs){assert(/^[a-z0-9.-]+$/.test(input.name));assert.equal(hash(readFileSync(resolve(goldens,'inputs',input.name))),input.sha256);}
const executions=[];
for(const item of manifest.cases){
 assert(/^case-[0-9]+$/.test(item.id));assert(/^[a-z0-9.-]+$/.test(item.input));
 const adjustment=item.render,render=['render','/goldens/inputs/'+item.input,'/out/files/'+item.id+'.jpg',
  ...['left','top','right','bottom'].map(key=>String(adjustment.crop[key])),
  ...['exposure','warmth','contrast','saturation'].map(key=>String(adjustment[key])),
  ...adjustment.regions.flatMap(region=>[region.shape,...['x','y','width','height','exposure'].map(key=>String(region[key]))])];
 const annotation=['annotation','/goldens/inputs/'+item.input,'/out/files/'+item.id+'.png','/goldens/reference/'+item.id+'.svg'];
 for(const args of[render,annotation]){
  const result=spawnSync('docker',['run','--rm','--network','none','--read-only','--tmpfs','/tmp','--memory','768m','--cpu-shares','256',
   '-e','VIPS_CONCURRENCY=1','-e','LD_LIBRARY_PATH=/usr/local/lib/unimich-photo-edit:/usr/local/lib:/lib/x86_64-linux-gnu:/usr/lib/x86_64-linux-gnu',
   '-e','FONTCONFIG_PATH=/etc/fonts','-e','MAGICK_CONFIGURE_PATH=/etc/ImageMagick','--entrypoint','/usr/local/bin/unimich-photo-edit-image',
   '-v',goldens+':/goldens:ro','-v',output+':/out',image,...args],{encoding:'utf8',maxBuffer:1024*1024});
  writeFileSync(resolve(output,'logs',item.id+'.'+args[0]+'.stdout'),result.stdout??'');writeFileSync(resolve(output,'logs',item.id+'.'+args[0]+'.stderr'),result.stderr??String(result.error??''));
  assert(result.status!==null&&![125,126,127].includes(result.status),'Docker or executable startup failed');
  executions.push({id:item.id,operation:args[0],exitCode:result.status});
 }
}
writeFileSync(resolve(output,'executions.json'),JSON.stringify(executions,null,2));
const verify=String.raw`
import fs from'node:fs';import sharp from'sharp';import{createHash}from'node:crypto';
const manifest=JSON.parse(fs.readFileSync('/goldens/manifest.json')),rows=[];
/** 返回候选bytes的SHA-256，不规范化图像或编码差异。 */
function hash(bytes){return createHash('sha256').update(bytes).digest('hex');}
/** 独立解码已完成file并返回完整元数据和raw摘要；文件缺失或损坏记录固定错误。 */
async function describe(file){try{const bytes=fs.readFileSync(file),metadata=await sharp(bytes).metadata(),raw=await sharp(bytes).raw().toBuffer();return{sha256:hash(bytes),bytes:bytes.length,width:metadata.width,height:metadata.height,channels:metadata.channels,hasProfile:metadata.hasProfile,rawSHA256:hash(raw)};}catch{return{error:'Candidate image unavailable or undecodable'};}}
for(const item of manifest.cases)rows.push({id:item.id,image:await describe('/out/files/'+item.id+'.jpg'),annotation:await describe('/out/files/'+item.id+'.png')});
process.stdout.write(JSON.stringify(rows));`;
const actual=JSON.parse(execFileSync('docker',['run','--rm','--network','none','--read-only','--tmpfs','/tmp','--memory','1g','-e','VIPS_CONCURRENCY=1','--entrypoint','node','-v',goldens+':/goldens:ro','-v',output+':/out:ro','-w','/usr/src/app/server',manifest.image,'--input-type=module','-e',verify],{encoding:'utf8',maxBuffer:4*1024*1024}));
const cases=manifest.cases.map(item=>{const result=actual.find(row=>row.id===item.id),differences=[];for(const key of['image','annotation']){try{assert.deepEqual(result[key],item[key]);assert.equal(executions.find(row=>row.id===item.id&&row.operation===(key==='image'?'render':'annotation')).exitCode,0);}catch{differences.push(key);}}return{id:item.id,input:item.input,label:item.label,passed:differences.length===0,differences,actual:result,expected:{image:item.image,annotation:item.annotation}};});
const summary={kind:'native_photo_edit_render_artifact_comparison',image,binarySHA256:hash(readFileSync(binary)),sourceImage:manifest.image,sourceSHA256:manifest.sourceSHA256,cases:cases.length,passed:cases.filter(item=>item.passed).length,renderPassed:cases.filter(item=>!item.differences.includes('image')).length,annotationPassed:cases.filter(item=>!item.differences.includes('annotation')).length,overallPassed:cases.every(item=>item.passed),normalization:'None: encoded bytes, full raw pixels and all recorded metadata compare exactly; annotation uses captured original SVG',goSVGGenerationAccepted:false,httpAcceptance:false};
writeFileSync(resolve(output,'cases.json'),JSON.stringify(cases,null,2));writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary));if(!summary.overallPassed)process.exitCode=1;
