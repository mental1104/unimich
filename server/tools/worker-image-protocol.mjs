import assert from 'node:assert/strict';
import fs from 'node:fs';

// 准备和复用外部构建上下文时均检查。首代缩略图工具支持 raw 帧，但不能补提直方图。
export function assertWorkerImageProtocol(native) {
  const binary = fs.readFileSync(native);
  assert(binary.includes('UMICRAW1'), 'Current worker raw-pixel protocol required; rebuild native image tool');
  assert(binary.includes('UNIMICH_THUMBNAIL_HISTOGRAM') && binary.includes('lumaBins'),
    'Current worker histogram protocol required; rebuild native image tool');
}
