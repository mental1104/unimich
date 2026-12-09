/** 核对冻结worker与既有稳定工具层的公共组件，生成独立版本清单层；不复制Node、应用、环境或媒体。 */
import fs from 'node:fs';
import path from 'node:path';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {execFileSync} from 'node:child_process';

const [state,context,output]=process.argv.slice(2);
assert([state,context,output].every(v=>v?.startsWith('/')),'Absolute state, build context and new output required');
assert(!fs.existsSync(output),'Output already exists');
const identity=JSON.parse(fs.readFileSync(state+'/identity.json'));
assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
const worker=JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1']))[0];
assert.equal(worker.Image,identity.worker);assert.equal(worker.Config.Labels['com.docker.compose.project'],identity.project);
assert(worker.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const components={ffmpeg:['panorama-runtime','/usr/lib/jellyfin-ffmpeg/ffmpeg'],libvips:['profile-image-runtime','/usr/local/lib/libvips.so.42'],exiftool:['photo-edit-metadata-runtime','/usr/local/lib/unimich-exiftool/exiftool'],imagemagick:['profile-image-runtime','/usr/local/lib/libMagickCore-7.Q16HDRI.so.10']};
const program=String.raw`
const fs=require('fs'),cp=require('child_process'),crypto=require('crypto');
const files=JSON.parse(process.argv[1]),raw=fs.readFileSync('/build/build-lock.json'),lock=JSON.parse(raw),entries=[...(lock.sources||[]),...(lock.packages||[])];
const vendor=require('module').createRequire(require.resolve('exiftool-vendored'));const exif= require('path').join(require('path').dirname(vendor.resolve('exiftool-vendored.pl/package.json')),'bin/exiftool');
const components={};
for(const[name,file]of Object.entries(files)){
 const source=name==='exiftool'?exif:file;
 const version=name==='exiftool'?cp.execFileSync('/usr/bin/perl',[source,'-ver'],{encoding:'utf8'}).trim():entries.find(v=>v.name===name)?.version;
 if(typeof version!=='string'||!version)throw Error('Missing source version: '+name);
 components[name]={version,file,sha256:crypto.createHash('sha256').update(fs.readFileSync(source)).digest('hex')};
}
console.log(JSON.stringify({components,lockSHA256:crypto.createHash('sha256').update(raw).digest('hex')}));
`;
const source=JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e',program,JSON.stringify(Object.fromEntries(Object.entries(components).map(([name,[,file]])=>[name,file])))],{encoding:'utf8',timeout:15000}));
for(const[name,[layer,file]]of Object.entries(components)){
 const bytes=fs.readFileSync(path.join(context,layer,file)),digest=createHash('sha256').update(bytes).digest('hex');
 assert.equal(digest,source.components[name].sha256,'Source/runtime component differs: '+name);
}
fs.mkdirSync(output,{mode:0o700});
fs.writeFileSync(output+'/tool-versions.json',JSON.stringify(source.components,null,2)+'\n');
fs.writeFileSync(output+'/tool-versions-source.json',JSON.stringify({sourceWorkerImage:identity.worker,sourceLockSHA256:source.lockSHA256,components:source.components,source:'Original public build lock plus actual ExifTool version, verified against copied native components',containsNode:false,containsApplication:false,containsPrivateData:false},null,2)+'\n');
console.log(JSON.stringify({sourceWorkerImage:identity.worker,versions:Object.fromEntries(Object.entries(source.components).map(([k,v])=>[k,v.version])),verifiedComponents:4}));
