/** 从冻结worker提取公开ExifTool/Perl及许可证到全新仓库外目录；不复制Node、应用、配置或认证文件。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {existsSync,mkdirSync,writeFileSync} from 'node:fs';
const [output]=process.argv.slice(2);
assert(output?.startsWith('/')&&!existsSync(output),'Fresh absolute output required');
mkdirSync(output,{recursive:true,mode:0o700});
const image='sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754';
const script=String.raw`
const fs=require('fs'),path=require('path'),crypto=require('crypto'),{createRequire}=require('module');
const files=[];
/** 只遍历显式公共运行时根，符号链接落为内容副本，保留输出同名布局与固定权限。 */
function copy(source,target=source){
 const info=fs.statSync(source),dest=path.join('/out',target);
 if(info.isDirectory()){fs.mkdirSync(dest,{recursive:true,mode:0o755});for(const name of fs.readdirSync(source).sort())copy(path.join(source,name),path.join(target,name));}
 else if(info.isFile()){fs.mkdirSync(path.dirname(dest),{recursive:true});fs.copyFileSync(source,dest);fs.chmodSync(dest,info.mode&0o111?0o755:0o644);fs.chownSync(dest,Number(process.env.OUTPUT_UID),Number(process.env.OUTPUT_GID));const bytes=fs.readFileSync(dest);files.push({path:target,bytes:bytes.length,sha256:crypto.createHash('sha256').update(bytes).digest('hex')});}
 else throw Error('Regular public runtime required');
}
for(const root of ['/usr/bin/perl','/usr/lib/x86_64-linux-gnu/perl-base','/usr/lib/x86_64-linux-gnu/perl/5.40','/usr/share/perl/5.40','/lib/x86_64-linux-gnu/libcrypt.so.1'])copy(root);
const requireVendor=createRequire(require.resolve('exiftool-vendored'));
const vendor=path.dirname(requireVendor.resolve('exiftool-vendored.pl/package.json'));
copy(path.join(vendor,'bin'),'/usr/local/lib/unimich-exiftool');
copy(path.join(vendor,'LICENSE'),'/usr/share/doc/unimich/photo-edit-metadata/EXIFTOOL-LICENSE');
copy('/usr/share/doc/perl/copyright','/usr/share/doc/unimich/photo-edit-metadata/PERL-COPYRIGHT');
copy('/usr/share/doc/libcrypt1/copyright','/usr/share/doc/unimich/photo-edit-metadata/LIBCRYPT-COPYRIGHT');
// 输出目录本身属于宿主调用者；新建子目录也交回，便于后续构建和归档。
function own(directory){fs.chownSync(directory,Number(process.env.OUTPUT_UID),Number(process.env.OUTPUT_GID));for(const name of fs.readdirSync(directory)){const item=path.join(directory,name);if(fs.statSync(item).isDirectory())own(item);}}
own('/out');process.stdout.write(JSON.stringify(files));
`;
const files=JSON.parse(execFileSync('docker',['run','--rm','--network','none','--read-only','--entrypoint','node','-w','/usr/src/app/server','-e',`OUTPUT_UID=${process.getuid()}`,'-e',`OUTPUT_GID=${process.getgid()}`,'-v',`${output}:/out`,image,'-e',script],{encoding:'utf8',maxBuffer:4*1024*1024}));
writeFileSync(output+'/usr/share/doc/unimich/photo-edit-metadata/SOURCE.json',JSON.stringify({image,kind:'native_photo_edit_embedded_metadata',exiftool:'13.59.3',perl:'5.40',files,excluded:['Node','TypeScript application','personal configuration','media','credentials']},null,2)+'\n');
console.log(JSON.stringify({files:files.length,bytes:files.reduce((sum,file)=>sum+file.bytes,0)}));
