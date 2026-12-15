<script lang="ts">
  import {
    mdiArrowLeft,
    mdiCheck,
    mdiChevronDown,
    mdiChevronLeft,
    mdiChevronRight,
    mdiClose,
    mdiCompareHorizontal,
    mdiEyeOutline,
    mdiFullscreen,
    mdiFullscreenExit,
    mdiImageOutline,
    mdiKeyboardOutline,
    mdiMenu,
    mdiMinus,
    mdiPlus,
    mdiShuffleVariant,
    mdiThemeLightDark,
    mdiTuneVariant,
    mdiViewDashboardOutline,
    mdiViewGridOutline,
  } from '@mdi/js';
  import { SvelteMap } from 'svelte/reactivity';
  import Frame from './Frame.svelte';
  import {
    balance,
    categories,
    crop,
    defaults,
    labels,
    layers,
    noise,
    src,
    stats,
    tips,
    topics,
    type Photo,
  } from './catalog.ts';

  let { photos }: { photos: Photo[] } = $props();
  let topic = $state(0),
    scene = $state(crop),
    group = $state(4),
    selected = $state(''),
    layer = $state('边缘距离');
  let returnWall = $state(false),
    light = $state(localStorage.getItem('lab-theme') === 'day'),
    popup = $state(''),
    wall = $state(false),
    hold = $state(false),
    full = $state(false),
    rail = $state(true),
    viewer = $state.raw<Photo>(),
    previous = $state('');
  let from = $state(''),
    to = $state(''),
    model = $state(''),
    lens = $state(''),
    shot = $state(''),
    min = $state<number>(),
    max = $state<number>(),
    eq = $state(false);
  let expanded = $state(false),
    compare = $state(false),
    blind = $state(false),
    pick = $state(''),
    sync = $state(true),
    multi = $state(false),
    slot = $state(0),
    order = $state.raw<Photo[]>([]),
    guides = $state(false),
    history = $state<string[]>([]);
  type View = { z: number; x: number; y: number };
  let views = $state<Record<string, View>>({});
  const kind = $derived(topic === 1 ? 3 : [crop, noise, balance].indexOf(scene));
  const filtered = $derived(
    photos.filter(
      (p) =>
        (!from || p.date >= from) &&
        (!to || p.date <= to) &&
        (!shot || p.shot === shot) &&
        (!model || p.model === model) &&
        (!lens || p.lens === lens) &&
        p[eq ? 'eq' : 'focal'] >= (min ?? 0) &&
        p[eq ? 'eq' : 'focal'] <= (max ?? Infinity),
    ),
  );
  const active = $derived(!!(from || to || model || lens || shot || min || max));
  const names = $derived(categories[kind] ?? topics[topic].slice(1));
  function match(p: Photo, i: number) {
    if (kind === 0) return p.crop === i;
    if (kind === 1) return p.noise === i;
    if (kind === 2) return p.balance === i;
    if (kind === 3) return p.land[i] >= 0;
    return topic === 7 || p.scenes.includes(topic + '/' + i);
  }
  const sets = $derived(names.map((_, i) => filtered.filter((p) => match(p, i))));
  const all = $derived([...new Set(sets.flat())]);
  const list = $derived([...(sets[group] ?? [])].sort((a, b) => (kind === 3 ? a.land[group] - b.land[group] : 0)));
  const current = $derived(list.find((p) => p.id === selected) ?? list[0]);
  const pool = $derived.by(() => {
    const counts = new SvelteMap<string, number>();
    for (const p of filtered) counts.set(p.key, (counts.get(p.key) ?? 0) + 1);
    return filtered.filter((p) => (counts.get(p.key) ?? 0) > 1);
  });
  const candidates = $derived(pool.filter((p) => p.key === order[0]?.key));
  const shown = $derived(order.slice(0, multi ? 4 : 2));
  const matrix = $derived(shown.length > 2 && shown.filter((p) => p.w * p.c[2] >= p.h * p.c[3]).length >= 2);
  const hidden = $derived(compare && blind && !pick);
  const modes = $derived(
    kind === 3 && current
      ? ([
          ...new Set(
            [
              defaults[group],
              current.geom?.[0],
              '天地比例',
              current.geom?.[2] ? '主峰与边缘' : '',
              current.geom?.[3] ? '倒影轴' : '',
              current.body ? '人物尺度' : '',
            ].filter(Boolean),
          ),
        ] as string[])
      : (layers[kind] ?? (scene === '景别与占幅' ? ['人物尺度', '人物站位'] : ['构图线'])),
  );
  const mode = $derived(layer === '原图' || modes.includes(layer) ? layer : modes[0]);
  const tip = $derived(
    tips[kind]?.[group] ??
      [
        [
          '试着把人物从中间移开，看看哪一侧需要更多空间。',
          '比较人物的纵向占幅，想想环境需要交代多少。',
          '',
          '顺着人物的朝向看过去，视线前方留下了什么？',
          '看相邻人物的轮廓有没有互相遮挡。',
        ],
        [],
        ['缩小照片，第一眼还能找到主体吗？', '', '', '从前景走到远处，寻找三层空间。', '留白里还有哪些细小变化？'],
        [
          '沿道路或岸线看向远方，视线最后停在哪里？',
          '比较两侧的形状，寻找打破对称的细节。',
          '留意边缘，哪些元素把视线引向内部？',
          '延长画面里的直线，观察它们相遇的方向。',
        ],
        ['眯眼看亮暗块的分布。', '切换黑白观察轮廓。', '只看剪影还能读出动作吗？', '留意最亮和最暗的两处。'],
        ['找出面积最大的颜色。', '比较冷暖区域的距离。', '观察少量异色如何吸引注意。', '哪个颜色最先吸引你？'],
        [],
        [
          '按机身和镜头筛选，比较常用组合。',
          '翻看样片，对照不同焦段。',
          '对照人物占幅与站位。',
          '在自己的图库里，可按已有标记复盘偏好。',
          '切换日期范围，比较取景变化。',
        ],
        [],
      ][topic]?.[group] ??
      '按离线语义标签归集的示例。',
  );
  function reset() {
    from = to = model = lens = shot = '';
    min = max = undefined;
    eq = false;
  }
  function choose(i: number, grid = false, id = '') {
    returnWall = wall && !grid && !!id;
    group = i;
    selected = id;
    wall = grid;
    popup = '';
    views = {};
    if (kind === 3) {
      scene = topics[1][i + 1];
      if (!id || !modes.includes(layer)) layer = defaults[i];
    }
    if (kind < 0) scene = names[i];
  }
  function navigate(t: number, i: number) {
    popup = '';
    wall = false;
    if (t === 6) {
      compare = false;
      start(i === 0);
      guides = i === 1;
      expanded = i === 2;
      multi = i === 3;
      return;
    }
    compare = false;
    topic = t;
    scene = topics[t][i + 1];
    const index = kind >= 0 && kind !== 3 ? [4, 0, 3][kind] : i;
    choose(
      sets[index]?.length
        ? index
        : kind !== 3 && kind >= 0
          ? Math.max(
              0,
              sets.findIndex((a) => a.length),
            )
          : index,
    );
    layer = modes[0];
    rail = true;
  }
  function step(n: number) {
    if (compare) {
      if (candidates.length > shown.length) replace(order[n > 0 ? shown.length : order.length - 1]);
      else slot = (slot + n + shown.length) % shown.length;
      return;
    }
    if (!current) return;
    selected = list[(list.indexOf(current) + n + list.length) % list.length].id;
    views = {};
  }
  function random() {
    const a = all.filter((p) => p !== current);
    const photo = a[Math.floor(Math.random() * a.length)] ?? current;
    if (photo)
      choose(
        sets.findIndex((s) => s.includes(photo)),
        false,
        photo.id,
      );
  }
  function begin(p: Photo, b: boolean) {
    const a = pool.filter((q) => q.key === p.key && q.id !== p.id);
    if (a.length === 0) return;
    expanded = false;
    order = [p, ...a];
    if (b) shuffle();
    blind = b;
    pick = '';
    history = [];
    compare = true;
    slot = 0;
    views = {};
    guides = false;
    popup = '';
  }
  function shuffle() {
    let a = [...order];
    for (let i = a.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      const temp = a[i];
      a[i] = a[j];
      a[j] = temp;
    }
    order = a;
  }
  function start(b: boolean) {
    const p = pool.find((q) => q.id === current?.id) ?? pool[0];
    if (p) begin(p, b);
    else popup = 'filter';
  }
  function next() {
    let keys = [...new Set(pool.map((p) => p.key))];
    const key = keys[(keys.indexOf(order[0].key) + 1) % keys.length];
    begin(
      pool.find((p) => p.key === key)!,
      blind,
    );
  }
  function replace(p: Photo) {
    let a = [...order],
      i = a.findIndex((q) => q.id === p.id);
    if (i < 0) return;
    if (i < shown.length) {
      slot = i;
      return;
    }
    const old = a[slot];
    a[slot] = p;
    a[i] = old;
    if (i === shown.length) a.push(...a.splice(i, 1));
    else a.splice(shown.length, 0, ...a.splice(i, 1));
    order = a;
    views = {};
    pick = '';
    history = [];
  }
  function vote(p: Photo) {
    if (p.id === pick) return;
    if (!blind) return;
    history = [...history, pick];
    pick = p.id;
    guides = true;
  }
  function undo() {
    pick = history.at(-1) ?? '';
    history = history.slice(0, -1);
    guides = !!pick;
  }
  function view(p: Photo) {
    return views[p.id] ?? { z: 1, x: 0, y: 0 };
  }
  function transform(p: Photo, z: number, x = 0, y = 0) {
    for (const q of compare && sync ? shown : [p]) views[q.id] = { z: Math.max(1, Math.min(5, z)), x, y };
  }
  function zoom(n: number) {
    const p = compare ? shown[slot] : current;
    if (p) transform(p, n ? view(p).z + n : 1);
  }
  function toggle() {
    if (layer === '原图') layer = modes.includes(previous) ? previous : modes[0];
    else {
      previous = mode;
      layer = '原图';
    }
  }
  function close() {
    if (viewer) viewer = undefined;
    else if (popup) popup = '';
    else if (full) void fullscreen();
    else if (compare) compare = false;
    else if (wall) wall = false;
    else if (returnWall) {
      wall = true;
      returnWall = false;
    }
  }
  async function fullscreen() {
    if (document.fullscreenElement) await document.exitFullscreen();
    else if (full) full = false;
    else {
      full = true;
      try {
        await document.documentElement.requestFullscreen();
      } catch {
        /* 保留页面内沉浸模式 */
      }
    }
  }
  function keydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      if (!document.fullscreenElement) close();
      return;
    }
    if (viewer || popup || e.target instanceof HTMLInputElement || e.target instanceof HTMLSelectElement || wall)
      return;
    if (e.code === 'Space') {
      e.preventDefault();
      hold = true;
    }
    switch (e.key) {
      case 'ArrowLeft':
      case 'ArrowRight': {
        e.preventDefault();
        step(e.key === 'ArrowLeft' ? -1 : 1);
        break;
      }
      case 'f': {
        void fullscreen();
        break;
      }
      case 'g': {
        if (!compare) toggle();
        else if (!hidden) guides = !guides;
        break;
      }
      case '+':
      case '=': {
        zoom(0.5);
        break;
      }
      case '-': {
        zoom(-0.5);
        break;
      }
      case '0': {
        zoom(0);
        break;
      }
    }
    if (compare) {
      if (e.key === 'Tab' && !e.shiftKey) {
        e.preventDefault();
        slot = (slot + 1) % shown.length;
      }
      if (e.key === 'z' && history.length > 0) undo();
      let i = Number(e.key) - 1;
      if (Number.isSafeInteger(i) && i >= 0 && i < shown.length) {
        slot = i;
        vote(shown[i]);
      }
      if (e.key === 'n') next();
    }
  }
  $effect(() => {
    const item = compare ? shown[slot] : current;
    if (item)
      requestAnimationFrame(() =>
        document.querySelector('.strip .selected')?.scrollIntoView({ block: 'nearest', inline: 'nearest' }),
      );
  });
  // Direct links only select local fixtures. No library requests or background jobs.
  const entry = new URLSearchParams(location.search).get('scene') ?? 'crop';
  switch (entry) {
    case 'intro': {
      popup = 'menu';
      break;
    }
    case 'noise': {
      navigate(2, 1);
      choose(2);
      layer = '显著性热力图';
      break;
    }
    case 'balance': {
      navigate(2, 2);
      break;
    }
    case 'compare':
    case 'blind': {
      navigate(2, 2);
      start(entry === 'blind');
      break;
    }
    case 'landscape': {
      navigate(1, 0);
      break;
    }
    case 'lake': {
      navigate(1, 3);
      break;
    }
  }
  let iframe = $state<HTMLIFrameElement>();
  function open(p: Photo) {
    localStorage.setItem('lang', 'zh-Hans');
    viewer = p;
  }
  $effect(() => {
    if (!viewer) return;
    let ready = false;
    const t = setInterval(() => {
      const doc = iframe?.contentDocument;
      if (doc?.querySelector('#immich-asset-viewer')) ready = true;
      else if (ready) viewer = undefined;
    }, 250);
    return () => clearInterval(t);
  });
</script>

<svelte:window
  onkeydown={keydown}
  onkeyup={(e) => {
    if (e.code === 'Space') hold = false;
  }}
  onblur={() => (hold = false)}
  onpointerup={() => (hold = false)}
  onpointercancel={() => (hold = false)}
/>
<svelte:document onfullscreenchange={() => (full = !!document.fullscreenElement)} />
{#snippet icon(path: string, n = 19)}<svg width={n} height={n} viewBox="0 0 24 24" aria-hidden="true"
    ><path fill="currentColor" d={path} /></svg
  >{/snippet}
{#snippet tool(name: string, path: string, fn: () => void, on = false)}
  <button type="button" class="tool" class:on title={name} aria-label={name} onclick={fn}>{@render icon(path)}</button>
{/snippet}
{#snippet controls()}
  {#if !hidden || !compare}
    <button
      type="button"
      class="tool"
      aria-label="按住查看原图"
      title="按住查看原图 · 空格"
      onpointerdown={(e) => {
        e.currentTarget.setPointerCapture(e.pointerId);
        hold = true;
      }}>{@render icon(mdiEyeOutline)}</button
    >
  {/if}
  {@render tool(full ? '退出全屏' : '全屏', full ? mdiFullscreenExit : mdiFullscreen, () => void fullscreen())}
{/snippet}
{#snippet zooms(p: Photo)}
  <div class="row zoom">
    {@render tool('缩小', mdiMinus, () => zoom(-0.5))}<button type="button" onclick={() => zoom(0)} title="适合窗口"
      >{view(p).z === 1 ? '适合' : Math.round(view(p).z * 100) + '%'}</button
    >{@render tool('放大', mdiPlus, () => zoom(0.5))}
  </div>
{/snippet}
{#snippet frame(p: Photo, l: string)}
  <Frame
    {p}
    layer={hold ? '' : l}
    zoom={view(p).z}
    pan={[view(p).x, view(p).y]}
    move={(x, y) => transform(p, view(p).z, x, y)}
  />
{/snippet}
{#snippet thumb(p: Photo, selected: boolean, fn: () => void)}
  <button
    type="button"
    class="thumb"
    class:selected
    onclick={fn}
    aria-label={'样片 ' + (compare ? candidates : list).indexOf(p)}><Frame {p} mini /></button
  >
{/snippet}
<div class="lab" class:light class:full>
  {#if !full}
    <header>
      <button type="button" class="brand" onclick={() => (popup = 'menu')}
        ><img src="/icon.svg" width="31" height="31" alt="" />Unimich</button
      >
      <span class="crumb">探索 /</span>
      <button type="button" class="entry" onclick={() => (popup = 'menu')}
        >摄影探索 {@render icon(mdiChevronDown)}</button
      >
      {#if !compare}<button type="button" class="topic" onclick={() => (popup = 'menu')}
          >{topics[topic][0]} / {scene} {@render icon(mdiChevronDown, 16)}</button
        >{:else}<b>相似场景</b>{/if}
      <span class="spacer"></span>
      <small>本地原型 · 模拟数据</small>
      {#if !compare}<button type="button" class:on={active} onclick={() => (popup = 'filter')}
          >{@render icon(mdiTuneVariant)} 筛选{active ? ' · ' + filtered.length : ''}</button
        >{/if}
      {@render tool('操作说明', mdiKeyboardOutline, () => (popup = 'keys'))}
      {@render tool('切换主题', mdiThemeLightDark, () => {
        light = !light;
        localStorage.setItem('lab-theme', light ? 'day' : 'night');
      })}
    </header>
  {/if}
  {#if compare}
    <section class="compare">
      <div class="bar">
        <button type="button" onclick={() => (compare = false)}>{@render icon(mdiArrowLeft)} 返回复盘</button>
        <div class="switch">
          {#each ['双图', '多图'] as t, i (i)}<button
              type="button"
              class:on={multi === !!i}
              onclick={() => {
                multi = !!i;
                slot = 0;
                if (!multi && history.length > 0) {
                  if (shown.every((p) => p.id !== pick)) pick = '';
                  history = pick ? [''] : [];
                }
              }}>{t}</button
            >{/each}
        </div>
        <button
          type="button"
          class:on={sync}
          onclick={() => {
            sync = !sync;
            if (sync) views = {};
          }}>{sync ? '同步缩放' : '独立缩放'}</button
        >
        {@render zooms(shown[slot])}
        {#if !hidden}<button type="button" class:on={guides} onclick={() => (guides = !guides)}>构图线</button>{/if}
        <span class="spacer"></span>
        <button type="button" class:on={blind} onclick={() => begin(order[0], !blind)}
          >{blind ? '退出盲选' : '开始盲选'}</button
        >
        <button type="button" disabled={new Set(pool.map((p) => p.key)).size < 2} onclick={next}
          >下一组 {@render icon(mdiChevronRight)}</button
        >
        {@render controls()}
      </div>
      <div
        class="pairs"
        class:matrix
        style:grid-template-columns={'repeat(' + (matrix ? 2 : shown.length) + ', minmax(0,1fr))'}
      >
        {#each shown as p, i (i)}
          <div class="pair" class:chosen={pick === p.id}>
            <div class="row top">
              <button type="button" class:on={slot === i} onclick={() => (slot = i)}
                >{String.fromCodePoint(65 + i)} {slot === i ? '· 当前' : ''}</button
              >
              <span class="spacer"></span>
              {#if !hidden}{@render tool('打开原照片', mdiImageOutline, () => open(p))}{/if}
              {#if blind}<button type="button" class="vote" class:on={pick === p.id} onclick={() => vote(p)}
                  >{pick === p.id ? '✓ 已选择' : '选这张'} {i + 1}</button
                >{/if}
            </div>
            <div class="canvas" role="presentation" onpointerdown={() => (slot = i)}>
              {@render frame(p, guides && !hidden ? '构图线' : '')}
            </div>
          </div>
        {/each}
      </div>
      <div class="row note">
        {#if hidden}先看画面，选一张你想留下的。<small>按 1 – {shown.length} 选择</small>
        {:else}<b>{pick ? '已揭示偏好' : '取景对照'}</b><small>同一底片的模拟取景 · 参数示意 · 不写入评分</small><button
            type="button"
            onclick={() => (expanded = !expanded)}>{expanded ? '收起差异' : '全部差异 ↗'}</button
          >
          {#if pick}<button type="button" onclick={undo}>撤销</button><button
              type="button"
              onclick={() => begin(order[0], true)}>重新盲选</button
            >{/if}
        {/if}
      </div>
      {#if !hidden}
        {const rows = $derived(labels.map((name, i) => ({ name, values: shown.map((p) => stats(p)[i]) })))}
        <div class="diff" class:expanded>
          {#if !expanded}
            <div class="summary" class:many={shown.length > 2}>
              {#each [0, 5, 6, 7, 9].filter((i) => new Set(rows[i].values).size > 1).slice(0, 3) as i (i)}
                <div>
                  <small>{rows[i].name}</small>
                  <div>
                    {#each rows[i].values as value, j (j)}<span
                        ><small>{String.fromCodePoint(65 + j)}</small> {value}</span
                      >{/each}
                  </div>
                </div>
              {/each}
            </div>
          {:else}
            {#each [true, false] as changed (changed)}
              {#each rows.filter((row) => new Set(row.values).size > 1 === changed) as row (row.name)}
                <div class="metric" class:muted={!changed}>
                  <span>{row.name}</span>{#each row.values as value, i (i)}<span
                      ><small>{String.fromCodePoint(65 + i)}</small> {value}</span
                    >{/each}
                </div>
              {/each}{/each}
          {/if}
        </div>
      {/if}
      <div class="film">
        <span>替换 {String.fromCodePoint(65 + slot)}</span>
        <div class="strip">
          {#each candidates as p (p.id)}{@render thumb(p, shown.includes(p), () => replace(p))}{/each}
        </div>
      </div>
    </section>
  {:else}
    <div class="layout" class:landscape={kind === 3} class:attention={kind === 1}>
      {#if !full && rail}
        <aside>
          <button type="button" class="heading" onclick={() => (popup = 'menu')}
            >{@render icon(mdiViewDashboardOutline)} {topics[topic][0]} {@render icon(mdiChevronDown, 16)}</button
          >
          {#if kind >= 0 && kind < 3}<div class="scenes">
              {#each topics[topic].slice(1) as name, i (i)}
                <button type="button" class:on={scene === name} onclick={() => navigate(topic, i)}>{name}</button>
              {/each}
            </div>{/if}
          <div class="scope"><span>范围内 · {all.length} 个取景</span><small>照片墙</small></div>
          <div class="rows">
            {#each names as name, i (i)}
              {const count = $derived(sets[i].length)}
              <div class="category" class:here={group === i}>
                <button type="button" disabled={!count} onclick={() => choose(i)}
                  >{#if i === [7, 6][kind]}{@render icon(mdiCheck, 16)}{/if}{name}</button
                >
                <button type="button" title={name + '照片墙'} disabled={!count} onclick={() => choose(i, true)}
                  >{count} ›</button
                >
              </div>
            {/each}
          </div>
          {#if kind === 0 || kind === 1}
            <div class="polarity">
              <button
                type="button"
                disabled={sets.slice(0, -1).every((a) => a.length === 0)}
                class:on={group !== names.length - 1}
                onclick={() =>
                  choose(
                    Math.max(
                      0,
                      sets.findIndex((a) => a.length),
                    ),
                  )}>待观察</button
              >
              <button
                type="button"
                disabled={!sets.at(-1)?.length}
                class:on={group === names.length - 1}
                onclick={() => choose(names.length - 1)}>正向案例</button
              >
            </div>
          {/if}
          <div class="asidefoot">
            <small>示意标注 · 仅供观察</small><button type="button" onclick={() => (popup = 'status')}
              >分析状态 ›</button
            >
          </div>
        </aside>
      {/if}
      <main>
        {#if wall}
          <div class="bar">
            <button type="button" onclick={() => (wall = false)}>{@render icon(mdiArrowLeft)} 返回单张</button><b
              >{names[group]}</b
            ><small>{list.length} 个取景</small>
          </div>
          <div class="wall">
            {#each list as p (p.id)}
              <button type="button" onclick={() => choose(group, false, p.id)}
                ><div><Frame {p} mini /></div>
                <span>{p.model} {p.focal} mm {p.shot}</span></button
              >
            {/each}
          </div>
        {:else if current}
          <div class="bar">
            {#if !full}{#if returnWall}{@render tool('返回照片墙', mdiArrowLeft, () => {
                  wall = true;
                  returnWall = false;
                })}{/if}{@render tool('复盘分类', mdiMenu, () => (rail = !rail))}{:else}<b>{scene}</b>{/if}
            <div class="switch layers">
              {#each ['原图', ...modes] as l (l)}
                <button type="button" class:on={mode === l} onclick={() => (layer = l)}>{l}</button>
              {/each}
            </div>
            <span class="spacer"></span>
            {@render zooms(current)}
            {@render tool('打开原照片', mdiImageOutline, () => open(current))}
            {@render controls()}
          </div>
          <div
            class="stage"
            class:split={kind === 1 && mode !== '原图' && current.w * current.c[2] < current.h * current.c[3]}
          >
            {#if kind === 1 && mode !== '原图' && current.w * current.c[2] < current.h * current.c[3]}
              <div class="reference"><Frame p={current} mini /><span>原图参照</span></div>
            {/if}
            <div class="analysis">{@render frame(current, mode)}</div>
            {#if list.length > 1}
              {@render tool('上一张', mdiChevronLeft, () => step(-1))}
              {@render tool('下一张', mdiChevronRight, () => step(1))}
            {/if}
          </div>
          <div class="caption">
            <div>
              <div class="row info">
                <small>本张</small><b
                  >{kind === 0 && group !== 7 ? '疑似 · ' : kind === 1 && group !== 6 ? '观察 · ' : ''}{names[group]}</b
                >
                {#if mode !== '原图' && !hold}
                  {#if mode === '重心连线'}<span class="legend">● 主体 <em>● 视觉重心</em> ＋ 中心</span>
                  {:else if mode === '干扰区域' && group !== 6}<span class="legend">● 主体 <em>◌ 注意区域</em></span>
                  {:else if mode.startsWith('显著性')}<small>暖色处可能更吸引视线</small>
                  {:else if mode === '明度对照'}<small>去色预览 · 比较轮廓两侧</small>
                  {:else if mode === '四象限'}<small>区域视觉权重 · 示意</small>
                  {:else if mode === '局部放大'}<small>3× 边缘细节</small>{/if}
                {/if}
              </div>
              <p>{topic === 7 ? current.model + ' · ' + current.lens + ' · ' + current.date + '\u{3000}' : ''}{tip}</p>
            </div>
            <span class="spacer"></span>
            <button
              type="button"
              class="action"
              disabled={!pool.includes(current)}
              title={pool.includes(current) ? '进入同场景对照' : '筛选范围内没有同组候选'}
              onclick={() => start(false)}>{@render icon(mdiCompareHorizontal)} 取景对照</button
            >
          </div>
          <div class="film">
            <button type="button" onclick={() => (wall = true)}
              >{@render icon(mdiViewGridOutline)} {list.indexOf(current) + 1} / {list.length}</button
            >
            <div class="strip">
              {#each list as p (p.id)}{@render thumb(p, p === current, () => {
                  selected = p.id;
                  views = {};
                })}{/each}
            </div>
            <span class="spacer"></span>
            <small>{current.shot} {current.focal} mm ƒ/{current.av}</small>
            <button type="button" onclick={random}>{@render icon(mdiShuffleVariant)} 随机案例</button>
          </div>
        {:else}<div class="empty">
            当前范围没有匹配的取景<button
              type="button"
              onclick={() => {
                reset();
                choose(group);
              }}>清除筛选</button
            ><button type="button" onclick={() => (popup = 'menu')}>切换场景</button>
          </div>
        {/if}
      </main>
    </div>
  {/if}
  {#if popup}
    <div
      class="shade"
      role="presentation"
      onclick={(e) => {
        if (e.target === e.currentTarget) popup = '';
      }}
    >
      <div class="modal" class:wide={popup === 'menu'} role="dialog" aria-modal="true" aria-label="摄影探索">
        <div class="row">
          <h2>{{ menu: '摄影探索', filter: '筛选样片', keys: '操作说明', status: '分析状态' }[popup]}</h2>
          <span class="spacer"></span>{@render tool('关闭', mdiClose, () => (popup = ''))}
        </div>
        {#if popup === 'menu'}
          <div class="directory">
            {#each topics as a, t (t)}
              <div class="topic-group">
                <button
                  type="button"
                  class="topic-cover"
                  aria-label={a[0] + '代表案例'}
                  onclick={() => navigate(t, [2, 0, 1, 0, 2, 1, 0, 0, 0][t])}
                  ><img src={'./media/' + photos.find((p) => p.cover === t)?.key + '.jpg'} alt="" /></button
                >
                <b>{a[0]}</b>
                <div>
                  {#each a.slice(1) as name, i (i)}<button
                      type="button"
                      class:on={scene === name}
                      onclick={() => navigate(t, i)}>{name}</button
                    >{/each}
                </div>
              </div>
            {/each}
          </div>
        {:else if popup === 'filter'}
          {#if pool.length === 0}<p>当前筛选范围没有可对照的同组样片。</p>{/if}
          <div class="filters">
            <label
              >机身<select bind:value={model}
                ><option value="">全部机身</option>{#each new Set(photos.map((p) => p.model)) as m (m)}<option
                    >{m}</option
                  >{/each}</select
              ></label
            >
            <label
              >镜头<select bind:value={lens}
                ><option value="">全部镜头</option>{#each new Set(photos.map((p) => p.lens)) as m (m)}<option
                    >{m}</option
                  >{/each}</select
              ></label
            >
            <label>起始日期<input type="date" bind:value={from} /></label><label
              >结束日期<input type="date" bind:value={to} /></label
            >
            <label
              >景别<select bind:value={shot}
                ><option value="">全部景别</option>{#each new Set(photos.map((p) => p.shot)) as m (m)}<option
                    >{m}</option
                  >{/each}</select
              ></label
            >
            <label
              >焦距口径<select bind:value={eq}
                ><option value={false}>实际焦距</option><option value={true}>等效焦距 · 估算</option></select
              ></label
            >
            <label>最短 mm<input type="number" min="1" bind:value={min} /></label><label
              >最长 mm<input type="number" min="1" bind:value={max} /></label
            >
          </div>
          <div class="row">
            <button type="button" onclick={reset}>重置</button><span class="spacer"></span><button
              type="button"
              class="action"
              onclick={() => {
                popup = '';
                if (list.length === 0 && all.length > 0) choose(sets.findIndex((a) => a.length));
              }}>本专题 · {all.length} 个取景</button
            >
          </div>
        {:else if popup === 'keys'}
          <p>← → 翻片或替换当前候选 空格 按住看原图</p>
          <p>G 隐藏或恢复标记 F 全屏 Esc 返回</p>
          <p>＋ / − 放大缩小 拖动平移 0 适合窗口</p>
          <p>Tab 切换对照位 1–4 选择 Z 撤销 N 下一组</p>
          <p>公开样片来自 Unsplash。裁切、分析、日期和拍摄参数为模拟数据，偏好仅在本次对照中有效。</p>
          {#if current && !compare}<small>样片来源 images.unsplash.com/photo-{current.source}</small>{/if}
        {:else}
          <p>当前范围 {all.length} 个模拟取景。以下演示缺失状态，均不计入分类。</p>
          {#each ['尚未分析 · 等待下一次后台处理', '分析失败 · 可继续查看照片，等待后台重试', '证据不足 · 无法确定边缘关节，暂不标注'] as state, i (i)}
            <button type="button" class="status" onclick={() => open(photos[i])}
              ><img src={src(photos[i])} alt="" />{state}</button
            >
          {/each}
        {/if}
      </div>
    </div>
  {/if}
  {#if viewer}
    <div class="viewer">
      <div class="bar">
        <button type="button" onclick={() => (viewer = undefined)}>{@render icon(mdiArrowLeft)} 返回复盘</button><small
          >原始样片 · 本地只读演示 · 参数模拟</small
        >
      </div>
      <iframe
        title="Unimich 照片查看器"
        bind:this={iframe}
        src={'/photos/aaaaaaaa-aaaa-4aaa-baaa-' +
          String(photos.findIndex((p) => p.id === viewer?.id)).padStart(12, '0')}
      ></iframe>
    </div>
  {/if}
</div>
