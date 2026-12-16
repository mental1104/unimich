<script lang="ts">
  import { mdiArrowRight, mdiCameraIris, mdiCompassOutline, mdiViewGridOutline } from '@mdi/js';
  import Frame from './Frame.svelte';
  import type { Photo } from './catalog.ts';
  import { albums, emptyJob, goals, progress, units, type Job } from './work.ts';

  let {
    photos,
    page = $bindable(),
    album = $bindable(),
    goal = $bindable(),
    jobs,
    save,
    run,
    open,
    children,
  }: {
    photos: Photo[];
    page: string;
    album: number;
    goal: number;
    jobs: Record<string, Job>;
    save: (job: Job) => void;
    run: (id: string) => void;
    open: (p: Photo) => void;
    children: import('svelte').Snippet;
  } = $props();
  const items = $derived(units(photos, album, goal));
  const job = $derived(jobs[album + '-' + goal] ?? emptyJob());
  const statusInfo = $derived(progress(items, job));
  const unit = $derived(goal ? '张' : '组');
  const entries = $derived(
    albums.flatMap((a, i) =>
      goals.map((g, j) => {
        const list = units(photos, i, j);
        return { a, i, j, g, count: list.length, ...progress(list, jobs[i + '-' + j] ?? emptyJob()) };
      }),
    ),
  );
  let preview = $state.raw<Photo>();
  let dialog: HTMLDialogElement;
  let offset = $state(0);
  const memories = $derived(
    albums.map((a, i) => ({ ...a, i, p: photos.find((p) => p.key === a.keys[offset % a.keys.length])! })),
  );
  function detail(i: number, j: number) {
    album = i;
    goal = j;
    page = 'detail';
  }
</script>

<div class="shell">
  <div class="links">
    {#each [['探索', mdiCompassOutline, 'explore'], ['工作室', mdiViewGridOutline, 'studio']] as l (l[0])}
      <button
        type="button"
        class:on={page === l[2] || (page === 'detail' && l[2] === 'studio')}
        onclick={() => (page = l[2])}
        ><svg width="21" height="21" viewBox="0 0 24 24"><path fill="currentColor" d={l[1]} /></svg>{l[0]}</button
      >
    {/each}
    <button type="button" class="sub" class:on={page === 'practice'} onclick={() => (page = 'practice')}
      ><svg width="17" height="17" viewBox="0 0 24 24"><path fill="currentColor" d={mdiCameraIris} /></svg
      >摄影练习</button
    >
  </div>
  {#if page === 'practice'}{@render children()}
  {:else}
    <div class="desk">
      {#if page === 'explore'}
        <div class="lineup">
          <h1>探索</h1>
          <span class="spacer"></span><button type="button" onclick={() => offset++}>换一批 ↻</button>
        </div>
        <p>从不同相簿里，重遇一些旧照片。</p>
        <div class="memories">
          {#each memories as m (m.i)}
            <div>
              <button type="button" class="image" onclick={() => open(m.p)}
                ><img class:portrait={m.p.h > m.p.w} src={'./media/' + m.p.key + '.jpg'} alt={m.name} /></button
              >
              <div class="lineup">
                <b>{m.name}</b><span class="spacer"></span><button type="button" onclick={() => detail(m.i, 0)}
                  >带到工作室 →</button
                >
              </div>
            </div>
          {/each}
        </div>
      {:else if page === 'studio'}
        <div class="lineup">
          <h1>工作室</h1>
        </div>
        <p>选一本相簿，决定这次要做什么。每项工作单独保存进度。</p>
        {#if entries.some((e) => e.done && !e.closed)}
          <h2>继续工作</h2>
          {#each entries.filter((e) => e.done && !e.closed) as e (e.i + '-' + e.j)}
            <button class="resume" type="button" onclick={() => detail(e.i, e.j)}
              ><img src={'./media/' + e.a.keys[0] + '.jpg'} alt="" />{e.a.name}
              {e.g}<span class="spacer"></span>{e.status} · {e.done} / {e.count} →</button
            >
          {/each}
        {/if}
        <h2>我的相簿 <small> 模拟相簿</small></h2>
        <div class="shelves">
          {#each albums as a, i (a.name)}
            <div>
              <button type="button" class="image" onclick={() => detail(i, 0)}
                ><img src={'./media/' + a.keys[0] + '.jpg'} alt={a.name} /></button
              >
              <h3>{a.name}</h3>
              {#each entries.filter((e) => e.i === i) as e (e.j)}
                <button type="button" class="goal" onclick={() => detail(i, e.j)}
                  >{e.g}<span class="spacer"></span><small
                    >{e.done ? e.status + ' · ' + e.done + '/' : ''}{e.count}{e.j ? ' 张' : ' 组'}</small
                  ><svg width="16" height="16" viewBox="0 0 24 24"><path fill="currentColor" d={mdiArrowRight} /></svg
                  ></button
                >
              {/each}
            </div>
          {/each}
        </div>
        <p>进度仅保存在当前浏览器。选片不会改变照片的评分或收藏。</p>
      {:else}
        <button type="button" onclick={() => (page = 'studio')}>← 全部相簿</button>
        <h1>{albums[album].name}</h1>
        <div class="lineup">
          {#each goals as g, i (g)}<button type="button" class:on={goal === i} onclick={() => (goal = i)}>{g}</button
            >{/each}
        </div>
        <div class="summarybox">
          <div class="lineup">
            <b>{statusInfo.status} {statusInfo.done} / {items.length} {unit}</b><span class="spacer"></span>
            {#if statusInfo.closed}<button type="button" onclick={() => save({ ...job, closed: false })}
                >重新打开</button
              >
            {:else if statusInfo.ready}<button
                type="button"
                class="action"
                onclick={() => save({ ...job, closed: true })}>确认完成</button
              >
            {:else if statusInfo.pending.length}<button
                type="button"
                class="action"
                onclick={() => run(statusInfo.pending[0][0].id)}
                >{statusInfo.done ? '继续' : '开始'}{goal ? '复盘' : '盲选'} →</button
              >{/if}
          </div>
          <p>
            {goal
              ? '逐张查看画面关系，标记已复盘或跳过。'
              : '每组盲选一张留作代表，也可以跳过整组。'}全部处理后手动确认完成。
          </p>
          {#if statusInfo.closed}<b>{job.note || '本次没有留下笔记'}</b>
          {:else}<input
              aria-label="复盘笔记"
              maxlength="200"
              placeholder="下次拍摄，想试试什么？（选填）"
              value={job.note}
              oninput={(e) => save({ ...job, note: e.currentTarget.value })}
            />{/if}
        </div>
        <div class="items">
          {#each items as list, i (list[0].id)}
            {const result = $derived(job.results[list[0].id])}
            {const p = $derived(list.find((p) => p.id === result) ?? list[0])}
            <button
              type="button"
              onclick={() => (statusInfo.closed ? ((preview = p), dialog.showModal()) : run(list[0].id))}
            >
              <div class="sample"><Frame {p} mini /></div>
              <div class="lineup">
                {goal ? '照片 ' + (i + 1) : '第 ' + (i + 1) + ' 组 · ' + list.length + ' 张'}<span class="spacer"
                ></span><small
                  >{result
                    ? result === 'skip'
                      ? '已跳过'
                      : goal
                        ? '已复盘'
                        : '已选 ' + (list.indexOf(p) + 1)
                    : '待处理'}</small
                >
              </div>
            </button>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</div>

<dialog bind:this={dialog} aria-label="查看取景" onclose={() => (preview = undefined)}>
  {#if preview}<Frame p={preview} mini />{/if}<button type="button" onclick={() => dialog.close()}>关闭预览 ×</button>
</dialog>

<style>
  dialog {
    width: 95vw;
    height: 94vh;
    border: 0;
    background: var(--stage);
    color: white;
  }
  dialog::backdrop {
    background: #000c;
  }
  dialog button {
    position: absolute;
    right: 15px;
    top: 15px;
    background: #13141acc;
  }
  .memories .image img {
    object-position: center 27%;
  }
  .memories .image img.portrait {
    object-fit: contain;
    background: var(--stage);
  }

  .shell {
    display: flex;
    flex: 1;
    min-height: 0;
  }
  .links {
    width: clamp(150px, 15vw, 235px);
    padding: 24px 12px;
    background: var(--side);
    display: flex;
    flex-direction: column;
    gap: 5px;
  }
  .links button {
    justify-content: flex-start;
    padding: 12px 17px;
    gap: 13px;
    border-radius: 25px;
    font-size: 16px;
  }
  .links .sub {
    padding-left: 34px;
    font-size: 14px;
  }
  .desk {
    overflow: auto;
    flex: 1;
    padding: 3vh 4vw 48px;
  }
  .lineup,
  .resume,
  .goal {
    display: flex;
    align-items: center;
    gap: 9px;
  }
  h1 {
    font-size: 32px;
    margin: 10px 0;
  }
  h2 {
    font-size: 19px;
    margin: 30px 0 16px;
  }
  h3 {
    font-size: 18px;
    margin: 14px 0 5px;
  }
  p {
    color: var(--dim);
    margin: 5px 0 22px;
  }
  .shelves,
  .items,
  .memories {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 1.6vw;
    margin-bottom: 26px;
  }
  .memories {
    grid-template-columns: 1.45fr 1fr;
    gap: 16px;
  }
  .memories > div:first-child {
    grid-row: span 2;
  }
  .image,
  .items button {
    width: 100%;
    padding: 0;
    display: block;
    overflow: hidden;
    border-radius: 12px;
  }
  img {
    display: block;
    object-fit: cover;
    width: 100%;
    height: 100%;
  }
  .shelves .image {
    height: clamp(180px, 21vw, 410px);
  }
  .memories .image {
    height: 31vh;
  }
  .memories > div:first-child .image {
    height: calc(62vh + 56px);
  }
  .memories .lineup {
    height: 40px;
  }
  .goal,
  .resume {
    width: 100%;
    justify-content: flex-start;
    padding: 12px 2px;
    border-top: 1px solid var(--line);
    border-radius: 0;
  }
  .resume img {
    width: 68px;
    height: 46px;
    border-radius: 6px;
  }
  .summarybox {
    background: var(--side);
    padding: 20px;
    margin: 22px 0;
    border-radius: 12px;
  }
  input {
    width: 100%;
    padding: 10px 14px;
    background: var(--base);
    border: 1px solid var(--line);
    border-radius: 7px;
  }
  .items {
    grid-template-columns: repeat(auto-fit, minmax(min(224px, 43%), 1fr));
  }
  .sample {
    height: clamp(160px, 18vw, 365px);
    position: relative;
    overflow: hidden;
    border-radius: 10px;
  }
  .items .lineup {
    padding: 10px;
  }
  @media (max-width: 1100px) {
    .shelves {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    .memories {
      grid-template-columns: 1fr 1fr;
    }
  }
</style>
