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
  // 独立入口靠近其首个下游，避免侧写文件的长连线穿过接入节点。
  for (const id of columns[0]?.slice() ?? []) {
    const targets = edges
      .filter((edge) => edge.from === id)
      .map((edge) => columns.findIndex((col) => col.includes(edge.to)));
    const target = Math.min(...targets);
    if (!Number.isFinite(target) || target <= 1) continue;
    columns[0].splice(columns[0].indexOf(id), 1);
    columns[target - 1].push(id);
  }
  const rows = Math.max(...columns.map((column) => column.length));
  const pitchX = nodeWidth + (compact ? 36 : 56);
  const pitchY = nodeHeight + (compact ? 12 : 24);
  const positions = new Map<NodeId, { x: number; y: number }>();
  for (const [column, ids] of columns.entries()) {
    // 一对一的末端分支沿用前置节点的行，避免平行依赖出现不必要的折弯。
    const parents = ids.map((id) => edges.find((edge) => edge.to === id)?.from);
    const align =
      ids.length > 1 && parents.every((parent) => parent !== undefined) && new Set(parents).size === ids.length;
    for (const [row, id] of ids.entries()) {
      const start = Math.floor((rows - 1) / 2) - Math.floor((ids.length - 1) / 2);
      positions.set(id, { x: column * pitchX, y: align ? positions.get(parents[row]!)!.y : (start + row) * pitchY });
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
