import { QueueName } from '@immich/sdk';
import { pipelineEdges, type NodeId, type PipelineNode } from './asset-pipeline.ts';

export const nodeWidth = 222;
export const nodeHeight = 152;

/** 逐层取出所有前置节点已定位的任务，过滤当前视图不存在的分支。 */
export function layoutPipeline(nodes: PipelineNode[], compact = false) {
  const pending = new Set(nodes.map((node) => node.queue));
  const edges = pipelineEdges.filter((edge) => pending.has(edge.from) && pending.has(edge.to));
  const columns: NodeId[][] = [];
  while (pending.size > 0) {
    const column = [...pending].filter((id) => edges.every((edge) => !(edge.to === id && pending.has(edge.from))));
    if (column.length === 0) throw new Error('Cyclic pipeline');
    columns.push(column);
    for (const id of column) pending.delete(id);
  }
  // 智能搜索的额外分支排在查重上方，让检测与识别沿同一水平线连接。
  const splitSearch =
    edges.some(({ to }) => to === 'scenes') && edges.some(({ to }) => to === QueueName.DuplicateDetection);
  const extra = edges.filter(({ to }) => to === 'photography' || to === 'semantic').length;
  const rows = Math.max(...columns.map((column) => column.length), splitSearch ? 4 + extra : 0);
  // 主链路使用固定行，同列旁路依照节点顺序排在主链路上方。
  const main = new Set(edges.filter(({ kind }) => kind === 'main').flatMap(({ from, to }) => [from, to]));
  const pitchX = nodeWidth + (compact ? 36 : 56);
  const pitchY = nodeHeight + (compact ? 12 : 24);
  const positions = new Map<NodeId, { x: number; y: number }>();
  for (const [column, ids] of columns.entries()) {
    // 一对一的末端分支沿用前置节点的行，避免平行依赖出现不必要的折弯。
    const parents = ids.map((id) => edges.find((edge) => edge.to === id)?.from);
    const align =
      ids.length > 1 && parents.every((parent) => parent !== undefined) && new Set(parents).size === ids.length;
    const mainIndex = ids.findIndex((id) => main.has(id));
    const start =
      mainIndex === -1
        ? Math.floor((rows - 1) / 2) - Math.floor((ids.length - 1) / 2)
        : Math.floor(rows / 2) - mainIndex;
    const offset =
      splitSearch && ids.includes(QueueName.SmartSearch)
        ? extra === 2
          ? 2
          : 1
        : splitSearch && ids.includes(QueueName.DuplicateDetection)
          ? extra === 2
            ? 0
            : -extra
          : 0;
    for (const [row, id] of ids.entries()) {
      positions.set(id, {
        x: column * pitchX,
        y: align ? positions.get(parents[row]!)!.y : (start + offset + row) * pitchY,
      });
    }
  }
  const paths = edges.map((edge) => {
    const a = positions.get(edge.from)!;
    const b = positions.get(edge.to)!;
    const x = a.x + nodeWidth;
    const y = a.y + nodeHeight / 2;
    const end = b.y + nodeHeight / 2;
    const mid = (x + b.x) / 2;
    return { ...edge, d: `M${x} ${y} C${mid} ${y} ${mid} ${end} ${b.x - 4} ${end}` };
  });
  return {
    positions,
    paths,
    width: (columns.length - 1) * pitchX + nodeWidth,
    height: (rows - 1) * pitchY + nodeHeight,
  };
}
