/** 从显式指定 Go 工具链的 zoneinfo.zip 提取名称表，供兼容原 Intl 不区分大小写校验；不复制时区规则或访问网络。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {writeFileSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
const archive=process.argv[2];assert(archive?.startsWith('/')&&archive.endsWith('/lib/time/zoneinfo.zip'));
const names=execFileSync('unzip',['-Z1',archive],{encoding:'utf8'}).trim().split('\n').filter(name=>name&&!name.endsWith('/')&&!name.includes('..')).sort();
assert(names.includes('Asia/Shanghai')&&names.includes('Etc/UTC'));
writeFileSync(fileURLToPath(new URL('../internal/config/iana-zone-names.json',import.meta.url)),JSON.stringify(names,null,2)+'\n');
console.log(JSON.stringify({zoneNames:names.length}));
