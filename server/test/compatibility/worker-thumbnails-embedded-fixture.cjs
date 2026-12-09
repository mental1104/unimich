/** 合成TIFF/NEF容器只用于ExifTool内嵌JPEG协议验证；不是相机RAW样本，也不代表RAW压缩开发验收。 */
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');

/** syntheticEmbeddedRaw 生成有真实TIFF IFD、未压缩RGB主图和缩略JPEG的字节；所有偏移均来自本次合成片段。 */
function syntheticEmbeddedRaw(jpeg){
 const width=600,height=400,raw=Buffer.alloc(width*height*3,117),entries=12,previewEntries=8,main=8,sub=main+2+entries*12+4,bits=sub+2+previewEntries*12+4,jpegOffset=bits+6,rawOffset=jpegOffset+jpeg.length,bytes=Buffer.alloc(rawOffset+raw.length);
 bytes.write('II');bytes.writeUInt16LE(42,2);bytes.writeUInt32LE(main,4);
 /** ifd 写一个固定类型的目录项，count>1的LONG值由调用方传入其目标偏移。 */
 function ifd(offset,items,next=0){bytes.writeUInt16LE(items.length,offset);for(let index=0;index<items.length;index++){const[tag,type,count,value]=items[index],at=offset+2+index*12;bytes.writeUInt16LE(tag,at);bytes.writeUInt16LE(type,at+2);bytes.writeUInt32LE(count,at+4);if(type===3&&count===1)bytes.writeUInt16LE(value,at+8);else bytes.writeUInt32LE(value,at+8);}bytes.writeUInt32LE(next,offset+2+items.length*12);}
 ifd(main,[[256,4,1,width],[257,4,1,height],[258,3,3,bits],[259,3,1,1],[262,3,1,2],[273,4,1,rawOffset],[274,3,1,1],[277,3,1,3],[278,4,1,height],[279,4,1,raw.length],[284,3,1,1],[330,4,1,sub]]);
 ifd(sub,[[254,4,1,1],[256,4,1,120],[257,4,1,80],[259,3,1,6],[262,3,1,6],[277,3,1,3],[513,4,1,jpegOffset],[514,4,1,jpeg.length]]);
 for(let index=0;index<3;index++)bytes.writeUInt16LE(8,bits+index*2);jpeg.copy(bytes,jpegOffset);raw.copy(bytes,rawOffset);return bytes;
}

/** main 在离线临时工具容器实际确认ExifTool从合成IFD识别的原标签，禁止访问其他媒体路径。 */
async function main(){const fs=require('node:fs'),sharp=r('sharp'),{exiftool}=r('exiftool-vendored'),{promisify}=require('node:util'),exec=promisify(require('node:child_process').execFile);try{const jpeg=await sharp({create:{width:120,height:80,channels:3,background:'#42a37c'}}).jpeg().toBuffer(),path='/tmp/unimich-worker-thumbnails-embedded.nef';fs.writeFileSync(path,syntheticEmbeddedRaw(jpeg));const tool=await exiftool.options.exiftoolPath();console.log((await exec(tool,['-a','-G1','-s',path])).stdout);for(const tag of ['JpgFromRaw2','JpgFromRaw','PreviewJXL','PreviewImage']){const result=await exec(tool,['-b','-'+tag,path],{encoding:'buffer'});console.log(tag,result.stdout.length);}}finally{await exiftool.end();}}
/** syntheticOrientationPng 保持PNG压缩像素逐字节不变，加入真实方向6的eXIf块，恢复后必须旋转而直接读source不会旋转。 */
function syntheticOrientationPng(source){
 const exif=Buffer.alloc(26);exif.write('II');exif.writeUInt16LE(42,2);exif.writeUInt32LE(8,4);exif.writeUInt16LE(1,8);exif.writeUInt16LE(274,10);exif.writeUInt16LE(3,12);exif.writeUInt32LE(1,14);exif.writeUInt16LE(6,18);
 const body=Buffer.concat([Buffer.from('eXIf'),exif]);let crc=0xffffffff;for(const byte of body){crc^=byte;for(let bit=0;bit<8;bit++)crc=(crc>>>1)^((crc&1)?0xedb88320:0);}const chunk=Buffer.alloc(exif.length+12);chunk.writeUInt32BE(exif.length);body.copy(chunk,4);chunk.writeUInt32BE((crc^0xffffffff)>>>0,chunk.length-4);
 return Buffer.concat([source.subarray(0,source.length-12),chunk,source.subarray(source.length-12)]);
}
module.exports={syntheticEmbeddedRaw,syntheticOrientationPng};if(require.main===module)main().catch(error=>{console.error(error);process.exitCode=1;});
