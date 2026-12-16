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
    mdiImageMultipleOutline,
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
  import Discovery from './Discovery.svelte';
  import Frame from './Frame.svelte';
  import Studio from './Studio.svelte';
  import { balance, categories, crop, defaults, layers, noise, src, tips, topics, type Photo } from './catalog.ts';
  import { differences, loadPack, observation } from './review.ts';
  import { albums, emptyJob, goals, progress, units, type Job } from './work.ts';

  let { photos }: { photos: Photo[] } = $props();
  let page = $state('practice'),
    album = $state(0),
    goal = $state(0),
    task = $state(''),
    warning = $state('');
  const storageKey = 'unimich-studio-demo-v1';
  function readJobs(): Record<string, Job> {
    try {
      return JSON.parse(localStorage.getItem(storageKey) ?? '{}') ?? {};
    } catch {
      return {};
    }
  }
  let jobs = $state(readJobs());
  const workKey = $derived(album + '-' + goal);
  const job = $derived(jobs[workKey] ?? emptyJob());
  const workItems = $derived(units(photos, album, goal));
  const batch = $derived(workItems.find((a) => a[0].id === task) ?? []);
  function save(value: Job) {
    jobs = { ...jobs, ...readJobs(), [workKey]: value };
    try {
      localStorage.setItem(storageKey, JSON.stringify(jobs));
      warning = '';
    } catch {
      warning = '无法保存到浏览器，进度仅在当前页面有效。';
    }
  }
  function run(id: string) {
    if (compare) leaveCompare();
    task = id;
    reset();
    applied = { ...draft };
    const p = batch[0];
    if (albums[album].land)
      navigate(
        1,
        p.land.findIndex((v) => v >= 0),
      );
    else {
      navigate(2, 2);
      choose(p.balance ?? 0, false, id);
      layer = '重心连线';
    }
    if (!goal) {
      home = true;
      multi = batch.length > 2;
      begin(p, true);
    }
  }
  function record(value: string) {
    if (!value) return;
    save({ ...job, results: { ...job.results, [task]: value }, closed: false });
    const pending = progress(workItems, job).pending;
    if (pending.length > 0) run(pending[0][0].id);
    else showHome();
  }
  let home = $state(false),
    quiet = $state(false),
    exercise = $state(false),
    trim = $state(0),
    problem = $state(''),
    local = $state.raw<Photo[]>([]),
    backHome = $state(false);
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
    guides = $state(false);
  type View = { z: number; x: number; y: number };
  let views = $state<Record<string, View>>({});
  const kind = $derived(topic === 1 ? 3 : [crop, noise, balance].indexOf(scene));
  const draft = $derived({ from, to, shot, model, lens, min, max, eq });
  let applied = $state({
    from: '',
    to: '',
    shot: '',
    model: '',
    lens: '',
    min: undefined as number | undefined,
    max: undefined as number | undefined,
    eq: false,
  });
  function within(p: Photo, q: typeof draft) {
    const f = q.eq ? p.eq : p.focal;
    return (
      (!q.from || p.date >= q.from) &&
      (!q.to || p.date <= q.to) &&
      (!q.shot || p.shot === q.shot) &&
      (!q.model || p.model === q.model) &&
      (!q.lens || p.lens === q.lens) &&
      f !== null &&
      f >= (q.min ?? 0) &&
      f <= (q.max ?? Infinity)
    );
  }
  const filtered = $derived(task ? batch : photos.filter((p) => within(p, applied)));
  const active = $derived(Object.values(applied).some(Boolean));
  const previewCount = $derived(photos.filter((p) => within(p, draft) && names.some((_, i) => match(p, i))).length);
  function filters() {
    ({ from, to, shot, model, lens, min, max, eq } = applied);
    popup = 'filter';
  }
  function apply() {
    const id = current?.id;
    applied = { ...draft };
    popup = '';
    views = {};
    exercise = false;
    if (id && list.some((p) => p.id === id)) selected = id;
    else if (list.length === 0 && all.length > 0) choose(sets.findIndex((a) => a.length > 0));
  }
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
    if (task) return batch;
    if (local.length > 0) return local;
    const keys = new Set((kind === 3 ? list : all).map((p) => p.key));
    const scope = kind === 3 ? list : filtered.filter((p) => keys.has(p.key));
    for (const p of scope) counts.set(p.key, (counts.get(p.key) ?? 0) + 1);
    return scope.filter((p) => (counts.get(p.key) ?? 0) > 1);
  });
  const candidates = $derived(pool.filter((p) => p.key === order[0]?.key));
  const shown = $derived(order.slice(0, multi ? 4 : 2));
  const matrix = $derived(shown.length > 2 && shown.filter((p) => p.w * p.c[2] >= p.h * p.c[3]).length >= 2);
  const land = $derived(local.length > 0 || kind === 3);
  const comparisonRows = $derived(differences(shown, land));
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
  const compareMode = $derived(
    local.length > 0
      ? '主峰与边缘'
      : kind === 3
        ? mode === '原图'
          ? defaults[group]
          : mode
        : kind === 2
          ? '重心连线'
          : kind === 1
            ? '干扰区域'
            : kind === 0
              ? '边缘距离'
              : '构图线',
  );
  function guideFor(p: Photo) {
    if (local.length > 0) return compareMode;
    if (land)
      return (compareMode === '主峰与边缘' && !p.geom?.[2]) ||
        (compareMode === '倒影轴' && !p.geom?.[3]) ||
        (compareMode === '人物尺度' && !p.body)
        ? defaults[group]
        : compareMode;
    if ((kind === 0 && p.crop === undefined) || (kind === 1 && p.noise === undefined)) return '构图线';
    return compareMode;
  }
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
    if (layer === '局部放大') layer = '边缘距离';
    exercise = false;
    trim = 0;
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
    if (compare) leaveCompare();
    if (t === 6) {
      if (home) {
        reset();
        applied = { ...draft };
        topic = 2;
        scene = balance;
        group = 3;
        selected = '';
        layer = '重心连线';
      }
      if (!current || !pool.includes(current)) {
        popup = 'unavailable';
        return;
      }
      multi = i === 3;
      start(i === 0);
      guides = i === 1;
      expanded = i === 2;
      return;
    }
    home = false;
    wall = false;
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
    if (kind === 2) trim = 0;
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
  type Round = { order: Photo[]; pick: string; slot: number; guides: boolean; multi: boolean };
  let history = $state.raw<Round[]>([]);
  let previousViews: Record<string, View> = {};
  function remember() {
    history = [...history.slice(-39), { order: [...order], pick, slot, guides, multi }];
  }
  function leaveCompare() {
    task = '';
    compare = false;
    home = backHome;
    local = [];
    views = previousViews;
    order = [];
    history = [];
    quiet = false;
    expanded = false;
    blind = false;
    multi = false;
    slot = 0;
    pick = '';
  }
  function begin(p: Photo, b: boolean) {
    const rest = pool.filter((q) => q.key === p.key && q.id !== p.id);
    if (rest.length === 0) return;
    if (!compare) {
      previousViews = views;
      backHome = home;
    }
    home = false;
    compare = true;
    order = [p, ...rest];
    if (rest.length < 2) multi = false;
    popup = '';
    resetPair(b);
  }
  function resetPair(b: boolean) {
    expanded = false;
    pick = '';
    history = [];
    guides = false;
    slot = 0;
    views = {};
    blind = b;
    if (!b) return;
    const a = [...order];
    // Randomize only the occupied slots. Off-screen candidates stay in the filmstrip.
    for (let i = shown.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      const temp = a[i];
      a[i] = a[j];
      a[j] = temp;
    }
    order = a;
  }
  function start(b: boolean) {
    if (current && pool.includes(current)) begin(current, b);
    else popup = 'unavailable';
  }
  function next() {
    const keys = [...new Set(pool.map((p) => p.key))];
    if (keys.length < 2) return;
    const key = keys[(keys.indexOf(order[0].key) + 1) % keys.length];
    begin(
      pool.find((p) => p.key === key)!,
      blind,
    );
  }
  function layout(m: boolean) {
    if (m === multi) return;
    if (blind) remember();
    multi = m;
    slot = 0;
    expanded = false;
    views = {};
    if (shown.every((p) => p.id !== pick)) {
      pick = '';
      if (blind) guides = false;
    }
  }
  function replace(p: Photo) {
    let a = [...order],
      i = a.findIndex((q) => q.id === p.id);
    if (i < 0) return;
    if (i < shown.length) {
      slot = i;
      return;
    }
    if (blind) remember();
    const old = a[slot];
    a[slot] = p;
    a[i] = old;
    if (i === shown.length) a.push(...a.splice(i, 1));
    else a.splice(shown.length, 0, ...a.splice(i, 1));
    order = a;
    views = {};
    expanded = false;
    pick = '';
    if (blind) guides = false;
  }
  function vote(p: Photo) {
    if (!blind || p.id === pick) return;
    remember();
    pick = p.id;
    guides = true;
  }
  function undo() {
    const saved = history.at(-1);
    if (!saved) return;
    history = history.slice(0, -1);
    order = saved.order;
    pick = saved.pick;
    multi = saved.multi;
    slot = saved.slot;
    guides = saved.guides;
    expanded = false;
    views = {};
  }
  function view(p: Photo) {
    return views[p.id] ?? { z: 1, x: 0, y: 0 };
  }
  function transform(p: Photo, z: number, x = 0, y = 0) {
    for (const q of compare && sync ? shown : [p]) views[q.id] = { z: Math.max(1, Math.min(5, z)), x, y };
  }
  function zoom(n: number) {
    if (!compare && (exercise || mode === '局部放大')) return;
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
    else if (quiet) quiet = false;
    else if (expanded) expanded = false;
    else if (exercise) exercise = false;
    else if (full) void fullscreen();
    else if (task) showHome();
    else if (home && page === 'detail') page = 'studio';
    else if (compare) leaveCompare();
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
    if (document.querySelector('dialog[open]')) return;
    if (e.key === 'Escape') {
      if (!document.fullscreenElement || quiet) close();
      return;
    }
    if (
      viewer ||
      popup ||
      home ||
      (e.target instanceof HTMLInputElement && (e.target.type !== 'range' || e.key.startsWith('Arrow'))) ||
      e.target instanceof HTMLSelectElement ||
      wall
    )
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
      case 'h': {
        quiet = !quiet;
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
  async function load(file: File) {
    problem = '';
    try {
      local = await loadPack(file);
      multi = false;
      begin(local[0], true);
    } catch {
      local = [];
      problem = '无法读取，请使用完整的本机 .unimich 样片包。';
    }
  }
  function showHome() {
    task = '';
    wall = false;
    exercise = false;
    returnWall = false;
    if (full) void fullscreen();
    if (compare) leaveCompare();
    popup = '';
    home = true;
    quiet = false;
    problem = '';
  }
  function practice(route: string) {
    if (route === 'menu') {
      popup = 'menu';
      return;
    }
    reset();
    applied = { ...draft };
    home = false;
    switch (route) {
      case 'balance': {
        navigate(2, 2);
        exercise = true;
        break;
      }
      case 'noise': {
        navigate(2, 1);
        choose(2);
        break;
      }
      case 'crop': {
        navigate(0, 2);
        choose(7, false, 'P8-0');
        break;
      }
      case 'lake': {
        navigate(1, 3);
        break;
      }
      case 'blind': {
        navigate(2, 1);
        home = true;
        start(true);
        break;
      }
    }
  }
  // Direct links only select local fixtures. No library requests or background jobs.
  const entry = new URLSearchParams(location.search).get('scene') ?? 'studio';
  switch (entry) {
    case 'studio':
    case 'explore': {
      home = true;
      page = entry;
      break;
    }
    case 'intro': {
      home = true;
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
    if (!viewer || viewer.image) return;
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
  {@render tool('纯照片 · H', mdiImageMultipleOutline, () => (quiet = true))}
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
    layer={hold || quiet || (exercise && !compare) ? '' : l}
    trim={exercise && kind === 2 && !compare && !hold && !quiet ? trim : 0}
    resize={exercise && kind === 2 && !compare && !quiet && !hold ? (value) => (trim = value) : undefined}
    dim={exercise && kind === 1 && !compare && !quiet && !hold ? trim : 0}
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
<div class="lab" class:light class:full class:quiet>
  {#if !full}
    <header>
      <button type="button" class="brand" onclick={showHome}
        ><img src="/icon.svg" width="31" height="31" alt="" />Unimich</button
      >
      {#if task}<button type="button" onclick={showHome}>← {albums[album].name}</button><b
          >{goals[goal]} · {workItems.indexOf(batch) + 1} / {workItems.length}</b
        ><span class="spacer"></span><button type="button" onclick={() => record('skip')}>跳过</button><button
          type="button"
          class="action"
          disabled={!goal && !pick}
          onclick={() => record(goal ? 'review' : pick)}>{goal ? '已复盘' : '确认选片'} →</button
        >{:else}
        {#if !home}<button type="button" class="entry" onclick={showHome}>摄影练习</button>{/if}
        {#if home && page === 'practice'}<button type="button" class="topic" onclick={() => (popup = 'menu')}
            >专题目录 {@render icon(mdiChevronDown, 16)}</button
          >
        {:else if !home && !compare}<button type="button" class="topic" onclick={() => (popup = 'menu')}
            >{topics[topic][0]} / {scene} {@render icon(mdiChevronDown, 16)}</button
          >
        {:else if compare}<b>相似场景</b>{#if !hidden}<small>{local.length > 0 ? '雪山与山峰' : scene}</small>{/if}{/if}
        <span class="spacer"></span>
        <small>{local.length > 0 ? '本机样片 · 仅本页可见' : '本地原型 · 模拟数据'}</small>
        {#if !compare && !home}<button type="button" class:on={active} onclick={filters}
            >{@render icon(mdiTuneVariant)} 筛选{active ? ' · ' + all.length : ''}</button
          >{/if}
      {/if}{@render tool('操作说明', mdiKeyboardOutline, () => (popup = 'keys'))}
      {@render tool('切换主题', mdiThemeLightDark, () => {
        light = !light;
        localStorage.setItem('lab-theme', light ? 'day' : 'night');
      })}
    </header>
  {/if}
  {#if quiet}<button type="button" class="restore" onclick={() => (quiet = false)}>退出纯照片 · H</button>{/if}
  {#if warning}<div role="alert">{warning}</div>{/if}{#if home}<Studio
      bind:page
      bind:album
      bind:goal
      {jobs}
      {save}
      {run}
      {open}
      {photos}><Discovery go={practice} load={(file) => void load(file)} {problem} /></Studio
    >
  {:else if compare}
    <section class="compare" class:drawer={expanded && !hidden && !quiet}>
      <div class="bar">
        <button type="button" onclick={() => (task ? showHome() : leaveCompare())}
          >{@render icon(mdiArrowLeft)} {task ? '返回相簿' : backHome ? '返回首页' : '返回复盘'}</button
        >
        <div class="switch">
          {#each ['双图', '多图'] as t, i (t)}
            <button
              type="button"
              disabled={i === 1 && order.length < 3}
              class:on={multi === !!i}
              onclick={() => layout(!!i)}>{t}</button
            >
          {/each}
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
        {#if !hidden}<button type="button" class:on={guides} onclick={() => (guides = !guides)}
            >{guides ? compareMode : '构图线'}</button
          >{/if}
        <span class="spacer"></span>
        {#if !task}<button type="button" class:on={blind} onclick={() => resetPair(!blind)}
            >{blind ? '退出盲选' : '开始盲选'}</button
          >
          <button type="button" disabled={new Set(pool.map((p) => p.key)).size < 2} onclick={next}
            >下一组 {@render icon(mdiChevronRight)}</button
          >{/if}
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
              {@render frame(p, guides && !hidden ? guideFor(p) : '')}
            </div>
          </div>
        {/each}
      </div>
      <div class="row note">
        {#if hidden}<span>只看画面，选一张想留下的。</span><small>按 1 – {shown.length} 选择</small>
        {:else}
          <b>{pick ? '已揭示偏好' : '取景对照'}</b>
          <small>{local.length > 0 ? '摄影快照与拍摄参数 · 仅本次选择' : '同一底片裁切 · 焦距与曝光为模拟值'}</small>
          <button type="button" onclick={() => (expanded = !expanded)}>{expanded ? '收起差异' : '全部差异 ↗'}</button>
        {/if}
        {#if history.length}<button type="button" onclick={undo}>撤销</button>{/if}
        {#if pick}<button type="button" onclick={() => resetPair(true)}>重新盲选</button>{/if}
      </div>
      {#if !hidden}
        {#if expanded}
          <section class="inspector" aria-label="全部差异">
            <div class="row">
              <b>取景与参数</b><span class="spacer"></span>{@render tool(
                '关闭参数',
                mdiClose,
                () => (expanded = false),
              )}
            </div>
            {#each [true, false] as changed (changed)}
              {#if comparisonRows.some((r) => r.changed === changed)}<h3>{changed ? '有变化' : '相同'}</h3>{/if}
              {#each comparisonRows.filter((r) => r.changed === changed) as row (row.name)}
                <div class="metric" class:muted={!changed}>
                  <span>{row.name}</span>
                  {#each row.values as value, i (i)}<span><small>{String.fromCodePoint(65 + i)}</small> {value}</span
                    >{/each}
                </div>
              {/each}
            {/each}
          </section>
        {:else if shown.length === 2}
          <div class="summary">
            {#each comparisonRows.filter((row) => row.changed).slice(0, 3) as row (row.name)}
              <div>
                <small>{row.name}</small>
                <div>
                  {#each row.values as value, i (i)}<span><small>{String.fromCodePoint(65 + i)}</small> {value}</span
                    >{/each}
                </div>
              </div>
            {/each}
          </div>
        {/if}
      {/if}
      <div class="film">
        <span>{candidates.length > shown.length ? '替换' : '选中'} {String.fromCodePoint(65 + slot)}</span>
        <div class="strip">
          {#each candidates as p (p.id)}{@render thumb(p, shown.includes(p), () => replace(p))}{/each}
        </div>
      </div>
    </section>
  {:else}
    <div class="layout" class:landscape={kind === 3} class:attention={kind === 1}>
      {#if !full && rail && !task}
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
            {#if !full && !task}{#if returnWall}{@render tool('返回照片墙', mdiArrowLeft, () => {
                  wall = true;
                  returnWall = false;
                })}{/if}{@render tool('复盘分类', mdiMenu, () => (rail = !rail))}{:else}<b>{scene}</b>{/if}
            <div class="switch layers">
              {#each ['原图', ...modes] as l (l)}
                <button
                  type="button"
                  class:on={!exercise && mode === l}
                  onclick={() => {
                    exercise = false;
                    layer = l;
                  }}>{l}</button
                >
              {/each}
            </div>
            <span class="spacer"></span>
            {#if kind === 2 || kind === 1}<button
                type="button"
                class:on={exercise}
                onclick={() => {
                  exercise = !exercise;
                  trim = kind === 1 ? 44 : 0;
                  views = {};
                }}>{kind === 2 ? '遮挡练习' : '压暗背景'}</button
              >{/if}
            {#if mode !== '局部放大' && !exercise}{@render zooms(current)}{/if}
            {@render tool('打开原照片', mdiImageOutline, () => open(current))}
            {@render controls()}
          </div>
          <div
            class="stage"
            class:split={kind === 1 &&
              (mode !== '原图' || exercise) &&
              current.w * current.c[2] < current.h * current.c[3]}
          >
            {#if kind === 1 && (mode !== '原图' || exercise) && current.w * current.c[2] < current.h * current.c[3]}
              <div class="reference"><Frame p={current} mini /><span>原图参照</span></div>
            {/if}
            <div class="analysis">{@render frame(current, mode)}</div>
            {#if list.length > 1}
              {#if !task}{@render tool('上一张', mdiChevronLeft, () => step(-1))}
                {@render tool('下一张', mdiChevronRight, () => step(1))}{/if}
            {/if}
          </div>
          {#if exercise}
            <div class="practice">
              <label for="trim">{kind === 1 ? '背景压暗 · 模拟' : '遮住右侧'}</label><input
                id="trim"
                type="range"
                min="0"
                max="80"
                bind:value={trim}
              /><output>{trim}%</output>
              <button type="button" onclick={() => (trim = 0)}>复位</button><button
                type="button"
                onclick={() => (exercise = false)}>结束练习</button
              >
            </div>
          {/if}
          <div class="caption">
            <div>
              <div class="row info">
                <small>本张</small><b
                  >{kind === 0 && group !== 7 ? '疑似 · ' : kind === 1 && group !== 6 ? '观察 · ' : ''}{names[group]}</b
                >
                {#if mode !== '原图' && !hold && !exercise}
                  {#if mode === '重心连线'}<span class="legend">● 主体 <em>● 视觉重心</em> ＋ 中心</span>
                  {:else if mode === '干扰区域' && group !== 6}<span class="legend">● 主体 <em>◌ 注意区域</em></span>
                  {:else if mode.startsWith('显著性')}<small>暖色处可能更吸引视线</small>
                  {:else if mode === '明度对照'}<small>去色预览 · 比较轮廓两侧</small>
                  {:else if mode === '四象限'}<small>区域视觉权重 · 示意</small>
                  {:else if mode === '局部放大'}<small>3× 边缘细节</small>{/if}
                {/if}
              </div>
              <p>
                {topic === 7 ? current.model + ' · ' + current.lens + ' · ' + current.date + '\u{3000}' : ''}{exercise
                  ? kind === 1
                    ? '拖动滑块，观察背景亮度如何影响人物轮廓。按住空格恢复原图。'
                    : current.id === 'M13-0'
                      ? '把边界拖到石堆左边，按住空格还原。人物在山谷里的位置看起来变了吗？'
                      : '拖动边界，再按住空格看完整画面。第一眼落在哪里？'
                  : observation(current, kind, group, tip)}
              </p>
            </div>
            <span class="spacer"></span>
            {#if !task}<button
                type="button"
                class="action"
                class:unavailable={!pool.includes(current)}
                title={pool.includes(current) ? '进入同场景对照' : '筛选范围内没有同组候选'}
                onclick={() => start(false)}>{@render icon(mdiCompareHorizontal)} 取景对照</button
              >{/if}
          </div>
          {#if !task}<div class="film">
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
            </div>{/if}
        {:else}<div class="empty">
            当前范围没有匹配的取景<button
              type="button"
              onclick={() => {
                reset();
                apply();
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
          <h2>
            {{
              menu: '摄影探索',
              filter: '筛选样片',
              keys: '操作说明',
              status: '分析状态',
              unavailable: '没有同组取景',
            }[popup]}
          </h2>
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
        {:else if popup === 'unavailable'}
          <p>当前筛选下，这张照片暂时没有同场景候选。可换一张胶卷里的照片，或调整筛选条件。</p>
          <div class="row">
            <button type="button" onclick={() => (popup = '')}>保留当前照片</button>
            {#if !home}<button type="button" class="action" onclick={filters}>调整筛选</button>{/if}
          </div>
        {:else if popup === 'filter'}
          <p>只统计本专题内符合条件的取景。取消或按 Esc 可保留当前结果。</p>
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
          {#if !previewCount}<p role="alert">本专题无匹配取景，请放宽筛选条件。</p>{/if}
          <div class="row">
            <button type="button" onclick={reset}>重置</button><span class="spacer"></span>
            <button type="button" onclick={() => (popup = '')}>取消</button>
            <button type="button" class="action" disabled={!previewCount} onclick={apply}
              >应用 · {previewCount} 个取景</button
            >
          </div>
        {:else if popup === 'keys'}
          <p>← → 翻片或替换当前候选 空格 按住看原图</p>
          <p>G 隐藏或恢复标记 F 全屏 H 纯照片 Esc 返回</p>
          <p>＋ / − 放大缩小 拖动平移 0 适合窗口</p>
          <p>Tab 切换对照位 1–4 选择 Z 撤销 N 下一组</p>
          <p>
            {local.length > 0
              ? '本机预览与快照点位仅在本页展示，退出后释放。'
              : '公开样片来自 Unsplash，拍摄参数与图层均为示意。'}偏好仅在本次对照中有效。
          </p>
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
          >{viewer.image ? '图库预览 · 只读' : '原始样片 · 本地只读演示 · 参数模拟'}</small
        >
      </div>
      {#if viewer.image}<div class="canvas"><Frame p={viewer} mini /></div>{:else}<iframe
          title="Unimich 照片查看器"
          bind:this={iframe}
          src={'/photos/aaaaaaaa-aaaa-4aaa-baaa-' +
            String(photos.findIndex((p) => p.id === viewer?.id)).padStart(12, '0')}
        ></iframe>{/if}
    </div>
  {/if}
</div>
