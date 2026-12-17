import {
  photoEditRequest,
  photoEditUrl,
  type PhotoEditOverview,
  type PhotoEditProject,
  type PhotoEditVersion,
} from '#lib/services/photo-edit-advice.service.ts';
import type { AssetResponseDto } from '@immich/sdk';

export type Revision = {
  asset: AssetResponseDto;
  children: Revision[];
  parent?: Revision;
  project?: string;
  record?: PhotoEditVersion;
};

// 只为可见且已经入库的作品建边。堆叠封面、文件名和时间都不能证明父子关系。
export function versionTree(assets: AssetResponseDto[], projects: PhotoEditProject[]) {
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
  const roots = [...nodes.values()].filter((node) => !node.parent);
  return { nodes, roots };
}

export async function historyFor(ids: string[], signal: AbortSignal) {
  const index = await photoEditRequest<PhotoEditOverview>(photoEditUrl(), { signal });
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
  return { projects, failed, enabled: index.enabled };
}

export function tips(node: Revision): Revision[] {
  return node.children.length > 0 ? node.children.flatMap((child) => tips(child)) : [node];
}
