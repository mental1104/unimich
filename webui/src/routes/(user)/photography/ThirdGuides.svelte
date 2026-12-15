<script lang="ts">
  import type { Point } from '#lib/utils/container-utils.ts';
  import { intersections, thirdLines } from './visual.ts';

  let {
    field,
    paths,
    w,
    h,
    bucket,
    guide,
  }: { field: string; paths: Point[][]; w: number; h: number; bucket: string; guide?: { from: Point; to: Point } } =
    $props();
  const horizontal = $derived(thirdLines.indexOf(field) >= 2);
  const vertices = $derived(paths.flat());
  const spaces = $derived.by(() => {
    const axis = horizontal ? 'y' : 'x';
    let first = vertices[0],
      last = vertices[0];
    for (const p of vertices) {
      if (p[axis] < first[axis]) first = p;
      if (p[axis] > last[axis]) last = p;
    }
    return [first, last].map((p, i) => ({
      x: p.x * w,
      y: p.y * h,
      edgeX: horizontal ? p.x * w : i * w,
      edgeY: horizontal ? i * h : p.y * h,
      value: Math.abs(i - p[axis]) * 100,
    }));
  });
</script>

<g data-testid="third-guides">
  {#each thirdLines as line, i (line)}
    {const active = $derived(line === field)}
    {const pos = $derived(((i % 2) + 1) / 3)}
    <line
      x1={i < 2 ? pos * w : 0}
      x2={i < 2 ? pos * w : w}
      y1={i < 2 ? 0 : pos * h}
      y2={i < 2 ? h : pos * h}
      stroke={active ? '#5bf5d6' : '#fff'}
      opacity={active ? 1 : 0.5}
      stroke-dasharray={active ? 'none' : '4 4'}
      stroke-width={active ? 2 : 1}
    />
  {/each}
  {#if field === 'placement'}
    {#if guide}<line
        data-testid="torso-axis"
        x1={guide.from.x * w}
        y1={guide.from.y * h}
        x2={guide.to.x * w}
        y2={guide.to.y * h}
        stroke="#5bf5d6"
        stroke-width="3"
        stroke-linecap="round"
      />{/if}
  {:else}
    {#each intersections[field] as corner (corner)}
      {const hit = $derived(bucket === corner || bucket === 'both')}
      <circle
        cx={(w * (corner.endsWith('Left') ? 1 : 2)) / 3}
        cy={(h * (corner.startsWith('top') ? 1 : 2)) / 3}
        r={hit ? 6 : 4}
        stroke="white"
        fill={hit ? '#00a889' : '#17242b'}
        stroke-width="1.5"
      />
    {/each}
  {/if}
  {#if guide && (bucket === 'near' || bucket === 'far')}
    <line
      data-testid="third-gap"
      x1={guide.from.x * w}
      y1={guide.from.y * h}
      x2={guide.to.x * w}
      y2={guide.to.y * h}
      stroke-dasharray="3 2"
      stroke="white"
    />
    <circle cx={guide.from.x * w} cy={guide.from.y * h} r="3" fill="#ffbf55" />
  {/if}
  {#each spaces as s, i (i)}
    <g data-testid="third-margin" stroke="white">
      <line x1={s.x} y1={s.y} x2={s.edgeX} y2={s.edgeY} stroke-width="1.5" />
      <path d={horizontal ? 'M' + (s.x - 4) + ' ' + s.y + 'h8' : 'M' + s.x + ' ' + (s.y - 4) + 'v8'} />
      <text
        x={Math.max(24, Math.min(w - 24, (s.x + s.edgeX) / 2 + (horizontal ? 24 : 0)))}
        y={Math.max(14, Math.min(h - 12, (s.y + s.edgeY) / 2 - (horizontal ? 0 : 7)))}
        text-anchor="middle"
        fill="white"
        font-size="12"
        stroke="#101719"
        stroke-width="3"
        paint-order="stroke">{s.value.toFixed(1)}%</text
      >
    </g>
  {/each}
</g>
