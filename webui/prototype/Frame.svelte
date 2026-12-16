<script lang="ts">
  import { scaleToFit } from '../src/lib/utils/container-utils.ts';
  import { height as coverage, position, src, type Photo } from './catalog.ts';

  let {
    p,
    layer = '',
    trim = 0,
    dim = 0,
    resize,
    zoom = 1,
    pan = [0, 0],
    mini = false,
    move = () => {},
  }: {
    p: Photo;
    layer?: string;
    trim?: number;
    dim?: number;
    resize?: (value: number) => void;
    zoom?: number;
    pan?: number[];
    mini?: boolean;
    move?: (x: number, y: number) => void;
  } = $props();
  let width = $state(0),
    height = $state(0);
  const rect = $derived(p.c);
  const size = $derived(scaleToFit({ width: p.w * rect[2], height: p.h * rect[3] }, { width, height }));
  const w = $derived(size.width),
    h = $derived(size.height);
  const s = $derived(position(p, p.subject)),
    e = $derived(position(p, p.eye)),
    f = $derived(
      position(p, p.crop === 7 && p.body ? [p.focus?.[0] ?? p.subject[0], p.body[3]] : (p.focus ?? p.subject)),
    );
  const x = (v: number) => ((v - rect[0]) * w) / rect[2],
    y = (v: number) => ((v - rect[1]) * h) / rect[3];
  const points = (path: string) =>
    path
      .split(' ')
      .map((a) => {
        const [u, v] = a.split(',').map(Number);
        return [x(u), y(v)].join(',');
      })
      .join(' ');
  const cyan = '#68e3f9',
    amber = '#ffca76';
  const id = $props.id();
  const detail = $derived(layer === '局部放大');
  const z = $derived(detail ? 3 : zoom);
  const clamp = (v: number) => Math.max(-(z - 1) / 2, Math.min((z - 1) / 2, v));
  const dx = $derived(clamp(detail ? ((50 - f[0]) * z) / 100 : pan[0])),
    dy = $derived(clamp(detail ? ((50 - f[1]) * z) / 100 : pan[1]));
  let dragging = $state(false);
  function adjust(event: PointerEvent) {
    if (!resize || !w) return;
    const box = (event.currentTarget as HTMLElement).getBoundingClientRect();
    resize(Math.max(0, Math.min(80, Math.round((0.5 - (event.clientX - box.left - box.width / 2) / w) * 100))));
  }
  function drag(event: PointerEvent) {
    if (resize && dragging && event.buttons) {
      adjust(event);
      return;
    }
    if (!dragging || !event.buttons || z <= 1) return;
    move(clamp(dx + event.movementX / w), clamp(dy + event.movementY / h));
  }

  const side = $derived(p.crop === 0 ? 2 : p.crop === 6 || p.crop === 1 ? Number(f[0] > 50) : 3);
  const edge = $derived([side === 0 ? 0 : side === 1 ? 100 : f[0], side === 2 ? 0 : side === 3 ? 100 : f[1]]);
</script>

<div
  class="frame"
  role="presentation"
  bind:clientWidth={width}
  bind:clientHeight={height}
  style:cursor={resize ? 'ew-resize' : zoom > 1 ? 'grab' : undefined}
  onpointerdown={(ev) => {
    dragging = true;
    adjust(ev);
    ev.currentTarget.setPointerCapture(ev.pointerId);
  }}
  onpointermove={drag}
  onlostpointercapture={() => (dragging = false)}
>
  <div class="window" style:width="{w}px" style:height="{h}px">
    <div class="print" style:transform={'translate(' + dx * 100 + '%,' + dy * 100 + '%) scale(' + z + ')'}>
      <img
        src={src(p)}
        alt=""
        draggable="false"
        style:width={10_000 / rect[2] + '%'}
        style:height={10_000 / rect[3] + '%'}
        style:left={(-rect[0] * 100) / rect[2] + '%'}
        style:top={(-rect[1] * 100) / rect[3] + '%'}
        class:mono={layer === '明度对照'}
      />
    </div>
    {#if dim > 0 && p.path}
      <svg width={w} height={h} aria-hidden="true">
        <defs
          ><filter id={id + 'blur'}><feGaussianBlur stdDeviation={Math.max(3, w / 45)} /></filter>
          <mask id={id + 'dim'}
            ><rect width={w} height={h} fill="white" /><polygon
              points={points(p.path)}
              fill="black"
              filter={'url(#' + id + 'blur)'}
            /></mask
          ></defs
        >
        <rect width={w} height={h} fill="black" opacity={dim / 100} mask={'url(#' + id + 'dim)'} />
      </svg>
    {/if}
    {#if trim > 0}<div class="mask" style:width={trim + '%'}></div>{/if}
    {#if !mini && layer && layer !== '原图' && w > 0}
      <svg width={w} height={h} aria-hidden="true">
        <defs
          ><radialGradient {id}
            ><stop stop-color="#fff59a" stop-opacity=".82" /><stop
              offset=".28"
              stop-color="#ff783f"
              stop-opacity=".6"
            /><stop offset=".64" stop-color="#f83b51" stop-opacity=".32" /><stop
              offset="1"
              stop-color="#6725ff"
              stop-opacity="0"
            /></radialGradient
          ></defs
        >
        <g transform={'translate(' + ((1 - z) / 2 + dx) * w + ' ' + ((1 - z) / 2 + dy) * h + ') scale(' + z + ')'}>
          {#snippet line(a: number, b: number, c: number, d: number, color = 'white', dash = '5 5')}
            <line x1={a + '%'} y1={b + '%'} x2={c + '%'} y2={d + '%'} stroke={color} stroke-dasharray={dash} />
          {/snippet}
          {#snippet dot(a: number, b: number, color: string)}
            <circle cx={a + '%'} cy={b + '%'} r={7 / z} stroke={color} stroke-width="2" fill="#0006" /><circle
              cx={a + '%'}
              cy={b + '%'}
              r={2 / z}
              fill={color}
            />
          {/snippet}
          {#snippet label(a: number, b: number, value: string, color = 'white')}
            {const len = $derived(value.length * 12 + 14)}
            <g
              transform={'translate(' +
                Math.max(len / 2 / z + 3, Math.min(w - len / 2 / z - 3, (a * w) / 100)) +
                ' ' +
                Math.max(15 / z, Math.min(h - 15 / z, (b * h) / 100)) +
                ') scale(' +
                1 / z +
                ')'}
            >
              <rect x={-len / 2} y="-12" width={len} height="24" rx="5" fill="#0c111bd9" /><text
                text-anchor="middle"
                y="4.5"
                font-size="13"
                fill={color}>{value}</text
              ></g
            >
          {/snippet}
          {#if ['边缘距离', '关键点', '安全距离', '局部放大'].includes(layer)}
            {#if layer === '安全距离'}<rect
                x="5%"
                y="5%"
                width="90%"
                height="90%"
                stroke={cyan}
                stroke-dasharray="6 5"
                fill="none"
              />{@render label(50, 8, '5% 参考', cyan)}{/if}
            {#if layer === '关键点'}
              {#each p.joints ?? [] as j (j)}{@render dot(position(p, j)[0], position(p, j)[1], cyan)}{/each}
            {:else}
              {@render line(f[0], f[1], edge[0], edge[1], amber, '')}
              {#if !detail}<circle
                  cx={f[0] + '%'}
                  cy={f[1] + '%'}
                  r="22"
                  fill="#ffca7612"
                  stroke={p.crop === 7 ? cyan : amber}
                  stroke-dasharray="3 3"
                />{/if}
              {@render dot(f[0], f[1], p.crop === 7 ? cyan : amber)}
              {#if layer === '边缘距离'}
                {#if side < 2}{@render line(
                    edge[0] === 0 ? 0.4 : 99.6,
                    f[1] - 5,
                    edge[0] === 0 ? 0.4 : 99.6,
                    f[1] + 5,
                    amber,
                    '',
                  )}
                {:else}{@render line(
                    f[0] - 5,
                    side === 2 ? 0.4 : 99.6,
                    f[0] + 5,
                    side === 2 ? 0.4 : 99.6,
                    amber,
                    '',
                  )}{/if}
                {@render line(
                  f[0],
                  f[1],
                  f[0] + (side === 1 ? -9 : 9),
                  f[1] + (side === 3 ? -9 : 9),
                  p.crop === 7 ? cyan : amber,
                  '',
                )}
                {@render label(
                  f[0] + (side === 1 ? -10 : 10),
                  f[1] + (side === 3 ? -9 : 9),
                  ['头顶', '腕部', '肘部', '膝部', '脚踝', '脚部', '侧边', '脚下'][p.crop ?? 7] +
                    ' ' +
                    Math.abs(f[side < 2 ? 0 : 1] - edge[side < 2 ? 0 : 1]).toFixed(1) +
                    '%',
                  p.crop === 7 ? cyan : amber,
                )}{/if}
            {/if}
          {:else if layer.startsWith('显著性')}
            <rect width="100%" height="100%" fill="#0e155a33" />
            {#each [p.hot, p.light, [...p.subject, 10, 14]] as q (q)}
              <ellipse
                cx={x(q[0])}
                cy={y(q[1])}
                rx={(w * q[2] * 1.2) / rect[2]}
                ry={(h * q[3] * 1.2) / rect[3]}
                fill={'url(#' + id + ')'}
              />{/each}
          {:else if ['干扰区域', '局部高亮', '主体轮廓', '明度对照'].includes(layer)}
            {#if layer === '主体轮廓' || layer === '明度对照'}<polygon
                points={points(p.path)}
                stroke={cyan}
                fill="#68e3f912"
              />{/if}
            {#if layer === '明度对照'}{@render label(s[0], s[1], '主体', cyan)}{@render label(
                p.key === 'P2' ? 80 : 15,
                30,
                '环境',
                amber,
              )}
            {:else if layer !== '主体轮廓'}
              {const q = $derived(layer === '局部高亮' ? p.light : p.hot)}
              {#if p.noise !== 6 || layer === '局部高亮'}
                <ellipse
                  cx={x(q[0])}
                  cy={y(q[1])}
                  rx={(w * q[2]) / rect[2]}
                  ry={(h * q[3]) / rect[3]}
                  stroke={amber}
                  stroke-dasharray="5 4"
                  fill="#ffca7622"
                />
              {:else}<polygon points={points(p.path)} stroke={cyan} fill="none" />{/if}
              {#if layer === '干扰区域'}{@render dot(s[0], s[1], cyan)}{/if}
            {/if}
          {:else if layer === '四象限'}
            {@render line(50, 0, 50, 100)}{@render line(0, 50, 100, 50)}
            {#each p.weight ?? [] as value, i (i)}{@render label(
                i % 2 ? 90 : 10,
                i < 2 ? 7 : 93,
                value + '%',
                amber,
              )}{/each}
          {:else if ['重心连线', '主体重心', '视觉重心', '几何中心', '构图线', '人物站位'].includes(layer)}
            {#if ['构图线', '人物站位'].includes(layer)}{#each [100 / 3, 200 / 3] as t (t)}{@render line(
                  t,
                  0,
                  t,
                  100,
                )}{@render line(0, t, 100, t)}{/each}{/if}
            {#if layer === '重心连线' || layer === '几何中心'}{@render line(
                50 - 900 / w,
                50,
                50 + 900 / w,
                50,
                'white',
                '',
              )}{@render line(50, 50 - 900 / h, 50, 50 + 900 / h, 'white', '')}{/if}
            {#if layer === '重心连线' || layer === '构图线'}{@render line(s[0], s[1], e[0], e[1])}{/if}
            {#if !['几何中心', '视觉重心'].includes(layer)}{@render dot(s[0], s[1], cyan)}{/if}
            {#if !['几何中心', '主体重心', '人物站位'].includes(layer)}{@render dot(e[0], e[1], amber)}{/if}
          {:else if layer === '人物尺度' && p.body}
            {const a = $derived(position(p, [0, p.body[1]])[1])}
            {@render line(s[0] + 7, a, s[0] + 7, a + coverage(p), cyan, '')}
            {#each [a, a + coverage(p)] as t (t)}{@render line(s[0] + 6, t, s[0] + 8, t, cyan, '')}{/each}
            {@render label(s[0] + 15, s[1], coverage(p).toFixed(1) + '%', cyan)}
          {:else if p.geom}
            {const [kind, path, peak, axis, ratios] = $derived(p.geom)}
            {#if layer === '主峰与边缘' && peak}
              {const [a, b] = $derived(position(p, peak))}
              {@render line(a, 0, a, b, cyan)}{@render line(a, b, a > 50 ? 100 : 0, b, cyan)}{@render dot(a, b, cyan)}
              {@render label(a + 6, b / 2, b.toFixed(1) + '%', cyan)}{@render label(
                a > 50 ? (a + 100) / 2 : a / 2,
                b - 4,
                Math.min(a, 100 - a).toFixed(1) + '%',
                cyan,
              )}
            {:else if layer === '倒影轴' && axis}
              {const b = $derived(position(p, [0, axis])[1])}
              {@render line(0, b, 100, b, cyan)}{@render label(15, b - 4, '远岸参考轴', cyan)}
            {:else if layer === '天地比例'}
              {#each ratios as r, i (i)}{#if r > 0}{@render label(
                    14,
                    8 + i * 9,
                    ['天空', '陆地', '水面'][i] + ' ' + r + '%',
                  )}{/if}{/each}
            {:else}
              <polyline points={points(path)} stroke={cyan} fill="none" />
              {#if kind === '地平线'}{@render label(
                  67,
                  position(p, [0, 45])[1] - 5,
                  position(p, [0, 45])[1].toFixed(1) + '%  ·  −0.32°',
                  cyan,
                )}{/if}
            {/if}
          {/if}
        </g></svg
      >
    {/if}
  </div>
</div>

<style>
  .mask {
    position: absolute;
    inset: 0 0 0 auto;
    background: var(--stage);
    border-left: 1px solid #ffffff88;
  }
  .frame,
  .window,
  .print {
    display: grid;
    place-items: center;
    overflow: hidden;
    position: relative;
    user-select: none;
    min-height: 0;
    min-width: 0;
  }
  .frame,
  .print {
    position: absolute;
    inset: 0;
    touch-action: none;
  }
  img,
  svg {
    position: absolute;
    pointer-events: none;
    max-width: none;
  }
  .mono {
    filter: grayscale(1);
  }
  svg {
    inset: 0;
  }
  line,
  circle,
  polygon[stroke],
  polyline,
  ellipse,
  rect[stroke] {
    vector-effect: non-scaling-stroke;
    stroke-width: 1.8px;
    filter: drop-shadow(0 0 1px #000) drop-shadow(0 1px 1px #0007);
  }
</style>
