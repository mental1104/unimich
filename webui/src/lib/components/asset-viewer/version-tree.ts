import {
  photoEditRequest,
  photoEditUrl,
  type PhotoEditOverview,
  type PhotoEditProject,
  type PhotoEditVersion,
} from '#lib/services/photo-edit-advice.service.ts';
import {
  AssetTypeEnum,
  deleteStacks,
  getAssetMetadata,
  getStack,
  removeAssetFromStack,
  updateBulkAssetMetadata,
  updateStack,
  type AssetResponseDto,
  type StackResponseDto,
} from '@immich/sdk';
import { sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex } from '@noble/hashes/utils.js';

export type Revision = {
  asset: AssetResponseDto;
  children: Revision[];
  parent?: Revision;
  project?: string;
  record?: PhotoEditVersion;
  rebased?: boolean;
};

// 只为可见且已经入库的作品建边。堆叠封面、文件名和时间都不能证明父子关系。
export function versionTree(
  assets: AssetResponseDto[],
  projects: PhotoEditProject[],
  parents = new Map<string, string>(),
) {
  const nodes = new Map<string, Revision>(assets.map((asset) => [asset.id, { asset, children: [] }]));
  for (const project of projects) {
    const source = nodes.get(project.assetId);
    if (!source) continue;
    const committed = new Set(project.versions.filter((v) => v.committedAt).map((v) => v.id));
    for (const record of project.versions) {
      const child = nodes.get(record.id);
      if (!child || !record.committedAt || child.record) continue;
      child.record = record;
      child.project = project.assetId;
      const parent = record.parentId
        ? committed.has(record.parentId)
          ? nodes.get(record.parentId)
          : undefined
        : source;
      if (!parent) continue;
      let ancestor: Revision | undefined = parent;
      while (ancestor && ancestor !== child) ancestor = ancestor.parent;
      if (ancestor) continue;
      child.parent = parent;
      parent.children.push(child);
    }
  }
  for (const [id, parentId] of parents) {
    const child = nodes.get(id),
      parent = nodes.get(parentId);
    if (!child || child.parent || !parent) continue;
    let ancestor: Revision | undefined = parent;
    while (ancestor && ancestor !== child) ancestor = ancestor.parent;
    if (ancestor) continue;
    child.parent = parent;
    child.rebased = true;
    parent.children.push(child);
  }
  const roots = [...nodes.values()].filter((node) => !node.parent);
  return { nodes, roots };
}

export async function historyFor(stackId: string, assets: AssetResponseDto[], signal: AbortSignal) {
  const ids = assets.map((a) => a.id);
  const index = assets.every((asset) => asset.type === AssetTypeEnum.Video)
    ? { projects: [], enabled: false }
    : await photoEditRequest<PhotoEditOverview>(photoEditUrl(), { signal });
  const pending = index.projects.filter((p) => ids.includes(p.assetId));
  const projects: PhotoEditProject[] = [];
  let failed = false;
  // 同一张照片可能再次作为独立编辑项目的输入。限制并发且保留能读取的项目。
  while (pending.length > 0 && !signal.aborted) {
    const batch = pending.splice(0, 4);
    const results = await Promise.allSettled(
      batch.map((p) => photoEditRequest<PhotoEditProject>(photoEditUrl(p.assetId), { signal })),
    );
    for (const result of results) {
      if (result.status === 'fulfilled') projects.push(result.value);
      else failed = true;
    }
  }
  // 原始项目的直接边优先。只对来源断开的根读取保存在照片上的堆叠关系。
  const parents = new Map<string, string>();
  const { roots } = versionTree(assets, projects);
  const tokens = new Map(ids.map((id) => [token(stackId, id), id]));
  if (roots.length > 1)
    while (roots.length > 0 && !signal.aborted) {
      await Promise.all(
        roots.splice(0, 4).map(async ({ asset }) => {
          try {
            const items = await getAssetMetadata({ id: asset.id }, { signal });
            const refs = items.find((item) => item.key === key)?.value?.parents;
            if (Array.isArray(refs)) {
              for (const ref of refs) {
                const id = tokens.get(ref);
                if (id && id !== asset.id) {
                  parents.set(asset.id, id);
                  break;
                }
              }
            }
          } catch {
            failed = true;
          }
        }),
      );
    }
  return { projects, parents, failed, enabled: index.enabled };
}

export function tips(node: Revision): Revision[] {
  return node.children.length > 0 ? node.children.flatMap((child) => tips(child)) : [node];
}

const key = 'fork.version-lineage';
// 普通元数据也可能被分享。只存本堆叠内可匹配的指纹，不写其他照片 ID、文件名或评语。
function token(stackId: string, id: string) {
  return bytesToHex(sha256(new TextEncoder().encode(stackId + ':' + id)));
}

// 移出中间节点后，原项目可能不在堆叠内。只接受仍指向同一堆叠成员的关系。
export async function hasSavedParent(stack: StackResponseDto, signal: AbortSignal) {
  const ids = new Map(stack.assets.map((a) => [token(stack.id, a.id), a.id]));
  for (let i = 0; i < stack.assets.length && !signal.aborted; i += 4) {
    const found = await Promise.allSettled(
      stack.assets.slice(i, i + 4).map(async (a) => {
        const items = await getAssetMetadata({ id: a.id }, { signal });
        const refs = items.find((item) => item.key === key)?.value?.parents;
        return Array.isArray(refs) && refs.some((ref) => ids.has(ref) && ids.get(ref) !== a.id);
      }),
    );
    if (found.some((r) => r.status === 'fulfilled' && r.value)) return true;
  }
  return false;
}

export async function detachVersion(stack: StackResponseDto, tree: ReturnType<typeof versionTree>, node: Revision) {
  const id = stack.id,
    assetId = node.asset.id;
  const latest = await getStack({ id });
  if (
    latest.primaryAssetId !== stack.primaryAssetId ||
    latest.assets.length !== tree.nodes.size ||
    latest.assets.some((a) => !tree.nodes.has(a.id))
  )
    throw new Error('Stack changed');
  if (latest.assets.length === 2) {
    await deleteStacks({ bulkIdsDto: { ids: [id] } });
    return;
  }
  // 移除前先保存会断开的边。原父仍在时优先匹配原父，移出失败不改变树。
  const items = [];
  for (const child of tree.nodes.values()) {
    if (child === node || !child.parent || (child.parent !== node && child.project !== assetId)) continue;
    const parents = [token(id, child.parent.asset.id)];
    if (child.parent === node && node.parent) parents.push(token(id, node.parent.asset.id));
    items.push({ assetId: child.asset.id, key, value: { parents } });
  }
  if (items.length > 0) await updateBulkAssetMetadata({ assetMetadataBulkUpsertDto: { items } });
  const remaining = latest.assets.filter((a) => a.id !== assetId);
  const primaryAssetId =
    latest.primaryAssetId === assetId
      ? (node.parent?.asset.id ?? node.children.at(0)?.asset.id ?? remaining[0].id)
      : latest.primaryAssetId;
  if (primaryAssetId !== latest.primaryAssetId) {
    await updateStack({ id, stackUpdateDto: { primaryAssetId } });
  }
  try {
    await removeAssetFromStack({ id, assetId });
  } catch (error) {
    // 网络中断可能发生在服务端完成之后，先回读再决定是否恢复封面。
    const actual = await getStack({ id });
    if (actual.assets.every((a) => a.id !== assetId)) return actual;
    if (primaryAssetId !== latest.primaryAssetId && actual.primaryAssetId === primaryAssetId) {
      await updateStack({ id, stackUpdateDto: { primaryAssetId: latest.primaryAssetId } });
    }
    throw error;
  }
  return { ...latest, primaryAssetId, assets: remaining };
}
