<script lang="ts">
  import { mdiArrowRight, mdiFolderOpenOutline, mdiShuffleVariant } from '@mdi/js';

  let { go, load, problem }: { go: (route: string) => void; load: (file: File) => void; problem: string } = $props();
  let file = $state<HTMLInputElement>();
  const stories = [
    ['balance', 'M13', '画面平衡', '遮住石堆，画面还平衡吗？', '拖动边界遮住石堆，再按住空格，看看视线落在哪里。'],
    ['lake', 'L2', '风光构图', '倒影要留多少？', '以远岸为参照，对比小屋、山体与水面的不同取舍。'],
    ['noise', 'P2', '背景视觉干扰', '你先看到光，还是人？', '在原图与热力图之间切换，沿发丝观察逆光的边界。'],
    ['crop', 'P8', '人像裁切', '脚下该留多少空间？', '先看完整的站姿，再比较脚踝附近的裁切。'],
    ['blind', 'M5', '同场景盲选', '两个取景，你会留下哪一张？', '隐藏拍摄参数，先凭直觉选一张，再看取景的差异。'],
  ];
  let index = $state(0);
  const story = $derived(stories[index]);
</script>

<div class="discover">
  <div class="feature">
    <button type="button" class="picture" onclick={() => go(story[0])}
      ><img src={'./media/' + story[1] + '.jpg'} alt={story[2]} /></button
    >
    <div class="pitch">
      <button type="button" class="swap" onclick={() => (index = (index + 1) % stories.length)}
        ><svg viewBox="0 0 24 24" width="17" height="17"><path fill="currentColor" d={mdiShuffleVariant} /></svg
        >换个案例</button
      >
      <small>今日练习 / {story[2]}</small>
      <h1>
        {#each story[3].split('，') as phrase, i (i)}{#if i > 0}，<br />{/if}{phrase}{/each}
      </h1>
      <p>{story[4]}</p>
      <button type="button" class="action" onclick={() => go(story[0])}
        >开始观察 <svg viewBox="0 0 24 24" width="18" height="18"><path fill="currentColor" d={mdiArrowRight} /></svg
        ></button
      >
    </div>
  </div>
  <div class="section">
    <h2>换个角度看照片</h2>
    <span class="spacer"></span>
    <input
      type="file"
      hidden
      accept=".unimich"
      bind:this={file}
      onchange={() => {
        if (file?.files?.[0]) load(file.files[0]);
        if (file) file.value = '';
      }}
    />
    <button type="button" title="选择本机 .unimich 样片包，照片仅在当前页面读取" onclick={() => file?.click()}
      ><svg viewBox="0 0 24 24" width="18" height="18"><path fill="currentColor" d={mdiFolderOpenOutline} /></svg
      >载入我的样片</button
    >
    <button type="button" onclick={() => go('menu')}>全部专题 ›</button>
  </div>
  {#if problem}<p role="alert">{problem}</p>{/if}
  <div class="stories">
    {#each stories.filter((a) => a !== story) as item (item[0])}
      <button type="button" onclick={() => go(item[0])}
        ><img src={'./media/' + item[1] + '.jpg'} alt="" /><small>{item[2]}</small><b>{item[3]}</b></button
      >
    {/each}
  </div>
</div>

<style>
  .discover {
    overflow: auto;
    padding: clamp(18px, 3.2vh, 48px) 5vw 36px;
    flex: 1;
  }
  .feature {
    display: grid;
    grid-template-columns: 64% 1fr;
    min-height: 310px;
    height: 48vh;
    background: var(--side);
    border-radius: 14px;
    overflow: hidden;
  }
  .picture,
  .stories button {
    padding: 0;
    overflow: hidden;
    text-align: left;
    white-space: normal;
  }
  .picture {
    position: relative;
    border-radius: 0;
  }
  img {
    width: 100%;
    object-fit: cover;
    object-position: center 42%;
    transition: transform 0.25s;
  }
  .picture img {
    position: absolute;
    inset: 0;
    height: 100%;
    object-position: center 70%;
  }
  button:hover img {
    transform: scale(1.018);
  }
  .pitch {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    justify-content: center;
    padding: 3vw;
    position: relative;
  }
  .swap {
    position: absolute;
    right: 14px;
    top: 12px;
    color: var(--dim);
    font-size: 13px;
  }
  h1 {
    font-size: clamp(24px, 2.4vw, 46px);
    line-height: 1.3;
    margin: 15px 0 8px;
    text-wrap: balance;
  }
  p {
    font-size: clamp(14px, 1.1vw, 19px);
    margin-bottom: 24px;
  }
  .pitch small {
    color: var(--accent);
    margin-top: 12px;
  }
  .section {
    display: flex;
    align-items: center;
    margin: 26px 0 13px;
  }
  h2 {
    margin: 0;
    font-size: 20px;
  }
  .stories {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 1.4vw;
  }
  .stories button {
    flex-direction: column;
    align-items: stretch;
    justify-content: flex-start;
    padding-bottom: 8px;
  }
  .stories img {
    height: clamp(100px, 17vh, 250px);
    border-radius: 9px;
    margin-bottom: 6px;
  }
  .stories b {
    font-size: clamp(14px, 1.13vw, 19px);
    font-weight: 550;
  }
  @media (max-width: 1080px) {
    .discover {
      padding: 16px 3vw;
    }
    .feature {
      grid-template-columns: 56% 1fr;
    }
    .stories {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
</style>
