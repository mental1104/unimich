/** 离线调用冻结原渲染/标注函数生成合成工件；参数为全新仓库外绝对目录。不读照片、数据库或模型配置。 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
const [outputArg]=process.argv.slice(2);
const repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
assert(outputArg?.startsWith('/'),'Absolute private output required');
const output=resolve(outputArg);assert(!existsSync(output)&&output!==repository&&!output.startsWith(repository+'/'),'Fresh output outside repository required');
mkdirSync(output,{recursive:true,mode:0o700});chmodSync(output,0o700);
const image='sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754';
const script=String.raw`
import fs from'node:fs';import{createHash}from'node:crypto';import sharp from'sharp';
import{PhotoEditAdviceService}from'./dist/services/photo-edit-advice.service.js';
import{renderPhotoEdit,renderPhotoEditAnnotation}from'./dist/utils/photo-edit-advice.js';
fs.mkdirSync('/out/inputs');fs.mkdirSync('/out/reference');
/** 返回只读bytes的SHA-256，不规范化编码或像素。 */
function hash(bytes){return createHash('sha256').update(bytes).digest('hex');}
/** 为正整数width/height生成确定性RGB，随后原预览函数生成真实模型输入JPEG。 */
function pixels(width,height){const bytes=Buffer.alloc(width*height*3);for(let y=0;y<height;y++)for(let x=0;x<width;x++){const i=(y*width+x)*3;bytes[i]=(x*13+y*7)%256;bytes[i+1]=(x*3+y*17)%256;bytes[i+2]=(x*11+y*5)%256;}return sharp(bytes,{raw:{width,height,channels:3}});}
const base={crop:{left:0,top:0,right:0,bottom:0},exposure:0,warmth:0,contrast:0,saturation:1,regions:[]};
const region={kind:'mask',shape:'ellipse',target:'Synthetic 1970',x:0,y:0,width:100,height:100,exposure:0};
const adjustments=[];
/** add保存base的独立合成参数，patch只覆盖本例字段，不修改共享base。 */
function add(name,patch={}){adjustments.push({name,render:{...structuredClone(base),...structuredClone(patch)}});}
add('neutral');
for(const exposure of[-1,-0.5,0.005,-0.005,0.125,-0.125,0.5,1])add('exposure-'+String(exposure),{exposure});
for(const saturation of[0.6,0.9,1.1,1.4])add('saturation-'+String(saturation),{saturation});
for(const contrast of[-0.3,0.3])add('contrast-'+String(contrast),{contrast});
for(const warmth of[-0.15,0.15])add('warmth-'+String(warmth),{warmth});
add('crop-maximum',{crop:{left:30,top:30,right:30,bottom:30}});
add('crop-fraction',{crop:{left:1.5,top:22.7,right:13.3,bottom:0.125}});
add('combined',{crop:{left:7,top:9,right:11,bottom:3},exposure:0.45,warmth:0.1,contrast:-0.2,saturation:1.3});
add('zero-region',{regions:[region]});
add('ellipse-positive',{regions:[{...region,exposure:1}]});
add('rectangle-negative',{regions:[{...region,shape:'rectangle',exposure:-1}]});
add('fraction-region',{regions:[{...region,x:13.7,y:22.3,width:35.1,height:42.8,exposure:0.321}]});
add('clipped-region',{regions:[{...region,kind:'light',x:97,y:97,width:100,height:100,exposure:0.456}]});
const overlapping=[{...region,x:5,y:5,width:80,height:80,exposure:1},{...region,shape:'rectangle',x:10,y:10,width:70,height:75,exposure:-1},{...region,kind:'light',x:20,y:20,width:60,height:60,exposure:0.125},{...region,kind:'light',shape:'rectangle',x:30,y:30,width:40,height:40,exposure:-0.005}];
add('four-overlap',{regions:overlapping});add('reversed-overlap',{regions:overlapping.toReversed()});
add('all-labels',{crop:{left:5,top:7,right:11,bottom:13},exposure:-0.125,warmth:0.15,contrast:0.3,saturation:0.6,regions:overlapping});
// 只截获原函数实际传入composite的SVG字节，原Sharp叠加与PNG编码仍照常执行。
let svgTarget=null;const composite=sharp.prototype.composite;
sharp.prototype.composite=function(inputs,...rest){if(svgTarget&&Buffer.isBuffer(inputs[0]?.input))fs.writeFileSync(svgTarget,inputs[0].input);return composite.call(this,inputs,...rest);};
/** describe读取已完成file并用冻结Sharp独立解码，返回完整编码及raw摘要。 */
async function describe(file){const bytes=fs.readFileSync(file),metadata=await sharp(bytes).metadata(),raw=await sharp(bytes).raw().toBuffer();return{sha256:hash(bytes),bytes:bytes.length,width:metadata.width,height:metadata.height,channels:metadata.channels,hasProfile:metadata.hasProfile,rawSHA256:hash(raw)};}
const cases=[],inputs=[];
for(const [width,height]of [[1,1],[31,19],[301,199]]){
 const name='synthetic-'+width+'x'+height+'.jpg',input='/out/inputs/'+name;
 await PhotoEditAdviceService.prototype.preview.call(null,await pixels(width,height).png().toBuffer(),input);
 inputs.push({name,sha256:hash(fs.readFileSync(input))});
 for(const adjustment of adjustments){
  const id='case-'+String(cases.length).padStart(3,'0'),rendered='/out/reference/'+id+'.jpg',annotation='/out/reference/'+id+'.png';
  await renderPhotoEdit(input,rendered,adjustment.render);
  svgTarget='/out/reference/'+id+'.svg';await renderPhotoEditAnnotation(input,annotation,adjustment.render);svgTarget=null;
  if(!fs.existsSync('/out/reference/'+id+'.svg'))throw Error('Original SVG capture failed');
  cases.push({id,input:name,label:adjustment.name,render:adjustment.render,image:await describe(rendered),annotation:await describe(annotation),svgSHA256:hash(fs.readFileSync('/out/reference/'+id+'.svg'))});
 }
}
sharp.prototype.composite=composite;
const manifest={kind:'original_photo_edit_render_artifacts',image:'${image}',sourceSHA256:hash(fs.readFileSync('/usr/src/app/server/dist/utils/photo-edit-advice.js')),versions:sharp.versions,inputs,cases,httpAcceptance:false};
fs.writeFileSync('/out/manifest.json',JSON.stringify(manifest,null,2));process.stdout.write(JSON.stringify({cases:cases.length,inputs:inputs.length,sourceSHA256:manifest.sourceSHA256}));
`;
const result=execFileSync('docker',['run','--rm','--network','none','--read-only','--tmpfs','/tmp','--memory','1g','--cpu-shares','256','-e','VIPS_CONCURRENCY=1','--entrypoint','node','-v',output+':/out','-w','/usr/src/app/server',image,'--input-type=module','-e',script],{encoding:'utf8',maxBuffer:1024*1024});
writeFileSync(resolve(output,'prepare-summary.json'),result);console.log(result);
