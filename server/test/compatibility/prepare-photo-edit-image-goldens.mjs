/** 在无网络、无数据库/图库挂载的冻结原镜像内生成修图参照；参数为全新仓库外绝对目录，输出仅含合成图片及原版结果。 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const [outputArg] = process.argv.slice(2);
const repository = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
assert(outputArg?.startsWith('/'), 'Absolute private output required');
const output = resolve(outputArg);
assert(!existsSync(output) && output !== repository && !output.startsWith(repository + '/'), 'Fresh output outside repository required');
mkdirSync(output, { recursive: true, mode: 0o700 });
chmodSync(output, 0o700);
const image = 'sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754';
const script = String.raw`
import fs from 'node:fs';
import {createHash} from 'node:crypto';
import sharp from 'sharp';
import {PhotoEditAdviceService} from './dist/services/photo-edit-advice.service.js';
import {measurePhotoEditImage} from './dist/utils/photo-edit-advice.js';
fs.mkdirSync('/out/inputs'); fs.mkdirSync('/out/reference');
/** 为 width/height 正整数尺寸生成确定性 RGB(A)；channels 为 3/4，pageHeight 非空时生成多页，返回自持有 Sharp 流水线。 */
function pixels(width,height,channels=3,pageHeight=undefined) {
  const bytes=Buffer.alloc(width*height*channels);
  for(let y=0;y<height;y++) for(let x=0;x<width;x++) {
    const offset=(y*width+x)*channels;
    bytes[offset]=(x*13+y*7)%256; bytes[offset+1]=(x*3+y*17)%256; bytes[offset+2]=(x*11+y*5)%256;
    if(channels===4) bytes[offset+3]=(x*7+y*11)%256;
  }
  return sharp(bytes,{raw:{width,height,channels,...(pageHeight&&{pageHeight})}});
}
/** 对只读 bytes 返回十六进制 SHA-256，不保留原缓冲区的引用。 */
function hash(bytes) { return createHash('sha256').update(bytes).digest('hex'); }
// 独立构造有效最小 TIFF；冻结库可能通过 Magick 解码，因此实际格式和上传许可必须读取原版结果。
const tiff=Buffer.alloc(126); tiff.write('II'); tiff.writeUInt16LE(42,2); tiff.writeUInt32LE(8,4);
const tags=[[256,3,1,1],[257,3,1,1],[258,3,1,8],[259,3,1,1],[262,3,1,1],[273,4,1,122],[277,3,1,1],[278,4,1,1],[279,4,1,1]];
tiff.writeUInt16LE(tags.length,8);
for(const [index,[tag,type,count,value]] of tags.entries()) {const offset=10+index*12;tiff.writeUInt16LE(tag,offset);tiff.writeUInt16LE(type,offset+2);tiff.writeUInt32LE(count,offset+4);tiff.writeUInt32LE(value,offset+8);}
tiff[122]=127;
const gif=Buffer.from('R0lGODlhAQABAIAAAP///wAAACH5BAEAAAAALAAAAAABAAEAAAICRAEAOw==','base64');
const thresholdPixels=Buffer.from([0,2,3,84,85,169,170,252,253,255].flatMap(value=>[value,value,value]));
const jobs=[
  ['small.png',pixels(64,48).png()],
  ['large-alpha.png',pixels(3601,1701,4).png()],
  ['alpha.png',pixels(101,79,4).png()],
  ['gray.png',pixels(101,79).toColourspace('b-w').png()],
  ['gray16.png',pixels(101,79).toColourspace('grey16').png()],
  ['rgb16.png',pixels(101,79).toColourspace('rgb16').png()],
  ['p3.png',pixels(301,199).withIccProfile('p3').png()],
  ['p3-alpha.png',pixels(301,199,4).withIccProfile('p3').png()],
  ['cmyk.jpg',pixels(301,199).toColourspace('cmyk').jpeg()],
  ['multi.webp',pixels(64,96,4,48).webp()],
  ['single.gif',gif],
  ['animated.gif',Buffer.concat([gif.subarray(0,-1),gif.subarray(19,-1),Buffer.from([59])])],
  ['threshold.png',sharp(thresholdPixels,{raw:{width:10,height:1,channels:3}}).png()],
  ['single.tiff',tiff],
  ['avif.avif',pixels(64,48).avif({effort:0})],
];
for(let orientation=1;orientation<=8;orientation++) jobs.push(['orientation-'+orientation+'.jpg',pixels(301,603).jpeg({quality:91}).withMetadata({orientation})]);
for(const width of [4800,4801,7200,9600,19201]) jobs.push(['shrink-'+width+'.jpg',pixels(width,251).jpeg({quality:91})]);
jobs.push(['large.webp',pixels(3601,1701).webp()]);
jobs.push(['thin.png',pixels(1,5001).png()]);
const rows=[];
for(const [name,pipeline] of jobs) {
  const input='/out/inputs/'+name;
  if(Buffer.isBuffer(pipeline)) fs.writeFileSync(input,pipeline);
  else await pipeline.toFile(input);
  const uploadBytes=fs.readFileSync(input);
  const metadata=await sharp(uploadBytes,{limitInputPixels:100000000}).metadata();
  const expected={format:metadata.format,width:metadata.width,height:metadata.height,pages:metadata.pages??1,
    compression:metadata.compression??null,uploadAccepted:['jpeg','png','webp','tiff','heif'].includes(metadata.format)&&
    (metadata.pages??1)===1&&(metadata.format!=='heif'||metadata.compression==='hevc')};
  const target='/out/reference/'+name+'.jpg';
  // 实际调用冻结服务的方法，而非在测试中重写待验证的预览算法。
  await PhotoEditAdviceService.prototype.preview.call(null,input,target);
  const encoded=fs.readFileSync(target), actual=await sharp(encoded).metadata(), raw=await sharp(encoded).raw().toBuffer();
  if(expected.uploadAccepted) {
    const uploadPreview='/out/reference/'+name+'.upload.jpg';
    await PhotoEditAdviceService.prototype.preview.call(null,uploadBytes,uploadPreview);
    if(hash(fs.readFileSync(uploadPreview))!==hash(encoded))throw Error('Source Buffer/file preview differs: '+name);
  }
  rows.push({name,inputSHA256:hash(fs.readFileSync(input)),metadata:expected,
    preview:{sha256:hash(encoded),bytes:encoded.length,width:actual.width,height:actual.height,
      channels:actual.channels,hasProfile:actual.hasProfile,rawSHA256:hash(raw)},
    histogram:await measurePhotoEditImage(target),sourceHistogram:await measurePhotoEditImage(input),
    metadataInput:'buffer',uploadPreviewMatchesPath:expected.uploadAccepted?true:null});
}
// 大尺寸 SVG 只读头部验证像素上限，不分配 100M 像素；损坏文件分别覆盖头部与延迟解码失败。
fs.writeFileSync('/out/inputs/pixel-limit.svg','<svg xmlns="http://www.w3.org/2000/svg" width="10001" height="10000"></svg>');
fs.writeFileSync('/out/inputs/corrupt.bin',Buffer.from('not-an-image'));
const jpeg=fs.readFileSync('/out/inputs/orientation-1.jpg');
fs.writeFileSync('/out/inputs/truncated.jpg',jpeg.subarray(0,Math.floor(jpeg.length/2)));
const failures=[];
for(const [name,operation] of [['pixel-limit.svg','inspect'],['corrupt.bin','inspect'],['truncated.jpg','preview']]) {
  let rejected=false;
  try {
    if(operation==='inspect') await sharp('/out/inputs/'+name,{limitInputPixels:100000000}).metadata();
    else await PhotoEditAdviceService.prototype.preview.call(null,'/out/inputs/'+name,'/out/reference/rejected.jpg');
  } catch { rejected=true; }
  if(!rejected) throw Error('Expected source rejection: '+name);
  failures.push({name,operation,rejected});
}
const sourceFile='/usr/src/app/server/dist/services/photo-edit-advice.service.js';
const manifest={kind:'original_photo_edit_image_artifacts',image:'${image}',versions:sharp.versions,capabilities:{tiff:sharp.format.tiff,gif:sharp.format.gif,heif:sharp.format.heif},
  sourceSHA256:hash(fs.readFileSync(sourceFile)),measurementSHA256:hash(fs.readFileSync('/usr/src/app/server/dist/utils/photo-edit-advice.js')),
  cases:rows,failures,httpAcceptance:false};
fs.writeFileSync('/out/manifest.json',JSON.stringify(manifest,null,2));
process.stdout.write(JSON.stringify({cases:rows.length,failures:failures.length,versions:sharp.versions}));
`;
const result = execFileSync('docker', ['run', '--rm', '--network', 'none', '--read-only', '--tmpfs', '/tmp',
  '--memory', '1500m', '-e', 'VIPS_CONCURRENCY=1', '--entrypoint', 'node', '-v', output + ':/out',
  '-w', '/usr/src/app/server', image, '--input-type=module', '-e', script], { encoding: 'utf8', maxBuffer: 2 * 1024 * 1024 });
writeFileSync(resolve(output, 'prepare-result.json'), result);
console.log(JSON.stringify({ output, reference: JSON.parse(result) }));
