import { AssetMediaStatus, getBaseUrl } from '@immich/sdk';
import { hmac } from '@noble/hashes/hmac.js';
import { sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex } from '@noble/hashes/utils.js';

type Reply = { status: string; id?: string };

// 分块读取，内存占用与视频大小无关；完整文件摘要和新鲜 HMAC 都在传输原片前计算。
export async function fingerprintFile(file: File, signal: AbortSignal, nonce?: Uint8Array) {
  const digest = sha256.create();
  const proof = nonce ? hmac.create(sha256, nonce) : undefined;
  for (let offset = 0; offset < file.size; offset += 1024 * 1024) {
    signal.throwIfAborted();
    const bytes = new Uint8Array(await file.slice(offset, offset + 1024 * 1024).arrayBuffer());
    digest.update(bytes);
    proof?.update(bytes);
  }
  signal.throwIfAborted();
  return { sha256: bytesToHex(digest.digest()), proof: proof ? bytesToHex(proof.digest()) : undefined };
}

let proofTail: Promise<void> | undefined;

// 保留上传队列的并行度，但同一页面只提交一个证明，避免一批视频争抢账号核验名额。
export async function contentPreflight(
  file: File,
  signal: AbortSignal,
  assertAccount: () => void,
  visibility?: string,
) {
  const previous = proofTail ?? Promise.resolve();
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  proofTail = previous.then(() => gate);
  let abort: (() => void) | undefined;
  try {
    await new Promise<void>((resolve, reject) => {
      if (signal.aborted) {
        reject(signal.reason);
        return;
      }
      abort = () => reject(signal.reason);
      signal.addEventListener('abort', abort, { once: true });
      void previous.then(resolve);
    });
    signal.throwIfAborted();
    return await verifyContentPreflight(file, signal, assertAccount, visibility);
  } finally {
    if (abort) {
      signal.removeEventListener('abort', abort);
    }
    release();
  }
}

// 只有明确的 upload-required 可以进入原片上传；繁忙、网络和未知提交结果由用户重试预检。
async function verifyContentPreflight(file: File, signal: AbortSignal, assertAccount: () => void, visibility?: string) {
  async function json(path: string, body?: object): Promise<{ data: unknown; status: number }> {
    assertAccount();
    const response = await fetch(`${getBaseUrl()}/fork/content/${path}`, {
      method: body ? 'POST' : 'GET',
      credentials: 'include',
      redirect: 'error',
      signal,
      headers: body ? { 'Content-Type': 'application/json' } : undefined,
      body: body ? JSON.stringify(body) : undefined,
    });
    assertAccount();
    if (!response.ok) {
      if (path === 'capabilities' && [404, 405, 501].includes(response.status)) {
        return { data: undefined, status: response.status };
      }
      throw new Error(`Content preflight failed (${response.status}); retry before uploading`);
    }
    return { data: await response.json(), status: response.status };
  }
  const { data, status: capabilityStatus } = await json('capabilities');
  if ([404, 405, 501].includes(capabilityStatus)) {
    return;
  }
  if (!data || typeof data !== 'object') {
    throw new Error('Invalid content capabilities; retry before uploading');
  } // 兼容不提供 Fork 协议的旧服务端。
  const capabilities = data as { enabled?: boolean; proofProtocols?: number[]; maxFileBytes?: number };
  if (!capabilities.proofProtocols?.includes(2)) {
    throw new Error('Content preflight protocol unavailable; retry before uploading');
  }
  if (
    capabilities.enabled !== true ||
    !Number.isSafeInteger(capabilities.maxFileBytes) ||
    !capabilities.maxFileBytes ||
    file.size > capabilities.maxFileBytes
  ) {
    throw new Error('Content preflight unavailable; retry before uploading');
  }
  const digest = await fingerprintFile(file, signal);
  const issued = await json('challenges', { sha256: digest.sha256, size: file.size, filename: file.name, protocol: 2 });
  const challenge = issued.data as { id: string; nonce: string; algorithm: string };
  if (issued.status !== 201 || !/^[\da-f-]{36}$/i.test(challenge.id) || challenge.algorithm !== 'hmac-sha256-file-v1') {
    throw new Error('Invalid content challenge');
  }
  const nonce = Uint8Array.from(atob(challenge.nonce), (byte) => byte.codePointAt(0)!);
  if (nonce.length !== 32) {
    throw new Error('Invalid content nonce');
  }
  const possession = await fingerprintFile(file, signal, nonce);
  if (digest.sha256 !== possession.sha256) {
    throw new Error('File changed during content preflight');
  }
  const path = `challenges/${challenge.id}/verify`;
  let result = await json(path, {
    proof: possession.proof,
    fileCreatedAt: new Date(file.lastModified).toISOString(),
    fileModifiedAt: new Date(file.lastModified).toISOString(),
    isFavorite: false,
    visibility,
  });
  const deadline = Date.now() + 24 * 60 * 60 * 1000;
  while (result.status === 202) {
    const pending = result.data as Reply;
    if (pending.status !== 'processing' || pending.id || Date.now() >= deadline) {
      throw new Error('Content verification interrupted; retry preflight');
    }
    await new Promise<void>((resolve) => setTimeout(resolve, 500));
    result = await json(path);
  }
  const reply = result.data as Reply;
  if (reply.status === 'upload-required' && !reply.id) {
    return;
  }
  if (!reply.id || !/^[\da-f-]{36}$/i.test(reply.id) || !['created', 'duplicate'].includes(reply.status)) {
    throw new Error('Content verification incomplete; retry preflight');
  }
  return { id: reply.id, status: reply.status === 'created' ? AssetMediaStatus.Created : AssetMediaStatus.Duplicate };
}
