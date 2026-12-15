<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { preferenceMutation, type BlindPreference } from '#lib/queries/photography.query.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import type { PhotoExif } from '#lib/utils/photo-review.ts';
  import { AssetMediaSize, type AssetResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiCheckCircle, mdiClose, mdiCompare, mdiGrid, mdiLightbulbOutline, mdiRefresh } from '@mdi/js';
  import { createMutation } from '@tanstack/svelte-query';
  import { onDestroy, onMount, type Snippet } from 'svelte';
  import { t } from 'svelte-i18n';
  import { comparePair } from './framing-pair.ts';

  type Props = {
    assets: AssetResponseDto[];
    preference?: Omit<BlindPreference, 'winner'>;
    differences?: Snippet;
    onnext?: () => void;
    onclose: () => void;
    onreview: (id: string) => void;
  };
  let { assets, onclose, onreview, differences, onnext, preference }: Props = $props();
  let dialog: HTMLDialogElement;
  const write = createMutation(preferenceMutation, () => queryClient);
  const abort = new AbortController();
  onDestroy(() => abort.abort());
  let saved = $state(false);
  async function persist(winner: string) {
    if (!preference) return;
    saved = false;
    try {
      await write.mutateAsync([{ preference: { ...preference, winner }, signal: abort.signal }]);
      if (!abort.signal.aborted) saved = winner !== '';
    } catch {
      // Mutation state supplies the retry message; retain the current blind choice.
    }
  }
  const sides = ['A', 'B'];
  const valid = $derived(assets.length === 2 && assets[0].id !== assets[1].id);
  const frames = $derived(
    valid
      ? assets.map((asset) => ({
          asset,
          key: [asset.id, asset.checksum, asset.thumbhash].join(':'),
          src: getAssetMediaUrl({ id: asset.id, size: AssetMediaSize.Preview, cacheKey: asset.thumbhash }),
        }))
      : [],
  );
  const key = $derived(frames.map((f) => f.key).join('|'));
  let current = $state('');
  let selection = $state<number>();
  let status = $state<('ready' | 'error' | undefined)[]>([]);
  const ready = $derived(valid && status[0] === 'ready' && status[1] === 'ready');
  const revealed = $derived(ready && selection !== undefined && current === key);

  // 切换照片或原片版本时，同时重置两张的加载状态和本次选择。
  $effect.pre(() => {
    if (current !== key) {
      current = key;
      status = [];
      selection = undefined;
      saved = false;
      write.reset();
    }
  });

  function metadata(asset: AssetResponseDto): PhotoExif {
    if (
      !authManager.authenticated ||
      authManager.isSharedLink ||
      authManager.user.id !== asset.ownerId ||
      !asset.hasMetadata
    ) {
      return {};
    }
    return asset.exifInfo ?? {};
  }
  const comparison = $derived(
    revealed ? comparePair(metadata(assets[0]), metadata(assets[1]), $t, $locale) : undefined,
  );

  function choose(index: number) {
    if (ready && !write.isPending) {
      selection = index;
      void persist(assets[index].id);
    }
  }

  onMount(() => {
    dialog.showModal();
    const keyboard = (e: KeyboardEvent) => {
      e.stopPropagation();
      if (e.type !== 'keydown' || e.isComposing || e.altKey || e.ctrlKey || e.metaKey) return;
      const index = ['a', '1'].includes(e.key.toLowerCase()) ? 0 : ['b', '2'].includes(e.key.toLowerCase()) ? 1 : -1;
      if (index >= 0) {
        e.preventDefault();
        choose(index);
      }
    };
    dialog.addEventListener('keydown', keyboard);
    dialog.addEventListener('keyup', keyboard);
    return () => {
      dialog.removeEventListener('keydown', keyboard);
      dialog.removeEventListener('keyup', keyboard);
      dialog.close();
    };
  });
</script>

<dialog
  bind:this={dialog}
  data-testid="framing-pair"
  aria-label={$t('framing_pair.title')}
  oncancel={(event) => {
    event.preventDefault();
    if (!write.isPending) onclose();
  }}
>
  <header>
    <Icon icon={mdiCompare} size="23" />
    <h2>{$t('framing_pair.title')}</h2>
    <span class="shortcuts">{$t('framing_pair.keyboard')}</span>
    {#if onnext}<button
        type="button"
        class="next"
        disabled={write.isPending}
        data-testid="review-next-pair"
        onclick={onnext}>{$t('photography.next_pair')}</button
      >{/if}
    <button type="button" aria-label={$t('close')} disabled={write.isPending} onclick={onclose}
      ><Icon icon={mdiClose} size="22" /></button
    >
  </header>
  {#if !valid}
    <p role="alert">{$t('framing_pair.invalid')}</p>
  {:else}
    <div class="body" class:revealed>
      {#if !revealed}
        <div class="prompt">
          <h3>{$t('framing_pair.prompt')}</h3>
          <p>{$t('framing_pair.hint')}</p>
        </div>
      {/if}
      <div class="photos">
        {#key key}
          {#each frames as frame, index (frame.key)}
            {const side = sides[index]}
            {const selected = $derived(revealed && selection === index)}
            {const label = $derived($t(selected ? 'framing_pair.chosen' : 'framing_pair.pick', { values: { side } }))}
            <div class="pane" class:selected>
              {#if status[index] === 'error'}
                <div class="failure">
                  <p role="alert">{side} · {$t('composition_review.error')}</p>
                  <button
                    type="button"
                    onclick={() => {
                      status[index] = undefined;
                    }}><Icon icon={mdiRefresh} size="17" />{$t('retry')}</button
                  >
                </div>
              {:else}
                <button
                  class="pick"
                  type="button"
                  data-testid={'framing-pick-' + side}
                  aria-label={label}
                  aria-keyshortcuts={side + ' ' + (index + 1)}
                  aria-pressed={selected}
                  disabled={!ready}
                  onclick={() => choose(index)}
                >
                  <span class="preview">
                    <img
                      src={frame.src}
                      alt={side}
                      draggable="false"
                      onload={() => {
                        status[index] = 'ready';
                      }}
                      onerror={() => {
                        status[index] = 'error';
                      }}
                    />
                    {#if status[index] !== 'ready'}
                      <span class="loading">{$t('loading')}</span>
                    {/if}
                  </span>
                  <span class="caption">
                    {#if selected}<Icon icon={mdiCheckCircle} size="18" />{/if}
                    {label}
                  </span>
                </button>
                {#if revealed}
                  <button
                    class="review"
                    type="button"
                    data-testid={'framing-review-' + side}
                    onclick={() => onreview(frame.asset.id)}
                  >
                    <Icon icon={mdiGrid} size="16" />
                    {$t('framing_pair.review', { values: { side } })}
                  </button>
                {/if}
              {/if}
            </div>
          {/each}
        {/key}
      </div>
      {#if comparison}
        <section aria-live="polite" data-testid="framing-results">
          {#if preference}<div class="mb-4 flex flex-wrap items-center justify-center gap-3 text-sm">
              {#if write.isPending}<span role="status">{$t('loading')}</span>{:else if write.isError}<span role="alert"
                  >{$t('photography_research.preference_error')}</span
                ><button type="button" onclick={() => selection !== undefined && persist(assets[selection].id)}
                  >{$t('retry')}</button
                >{:else if saved}<span>{$t('photography_research.preference_saved')}</span>{/if}
              <button
                type="button"
                disabled={write.isPending}
                onclick={async () => {
                  await persist('');
                  if (!write.isError) selection = undefined;
                }}>{$t('undo')}</button
              >
            </div>{/if}
          {@render differences?.()}
          {#if comparison.rows.length > 0}
            <table>
              <caption>{$t(comparison.changed ? 'framing_pair.different' : 'framing_pair.same')}</caption>
              <thead>
                <tr><th scope="col">A</th><th scope="col">{$t('photo_review.settings')}</th><th scope="col">B</th></tr>
              </thead>
              <tbody>
                {#each comparison.rows as row (row.name)}
                  <tr class:changed={row.differs}>
                    <td>{row.a ?? $t('photo_review.missing')}</td>
                    <th scope="row">{row.name}</th>
                    <td>{row.b ?? $t('photo_review.missing')}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          {:else}
            <p>{$t('framing_pair.missing')}</p>
          {/if}
          <div class="exercise">
            <h3><Icon icon={mdiLightbulbOutline} size="18" />{$t('composition_review.tip')}</h3>
            <p>{comparison.exercise}</p>
          </div>
        </section>
      {/if}
    </div>
  {/if}
</dialog>

<style>
  dialog {
    --border: #303743;
    --gold: #ffe08d;
    --hint: #aeb9ca;
    position: fixed;
    inset: 0;
    margin: 0;
    padding: 0;
    width: 100%;
    height: 100dvh;
    max-height: none;
    max-width: none;
    overflow-y: auto;
    overscroll-behavior: contain;
    background: #0e1117;
    color: #edf0f6;
    color-scheme: dark;
    font-size: 14px;
    text-align: center;
  }
  dialog::backdrop {
    background: #0e1117;
  }
  header,
  button,
  .caption,
  .exercise h3 {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  header {
    position: sticky;
    top: 0;
    z-index: 2;
    padding: calc(6px + env(safe-area-inset-top)) 16px 6px;
    background: #181d25;
    border-bottom: 1px solid var(--border);
  }
  h2,
  h3 {
    font-size: 17px;
    font-weight: 600;
  }
  header button {
    margin-inline-start: auto;
    width: 44px;
  }
  header .next {
    width: auto;
    color: #8bd7ff;
  }
  .next + button {
    margin-inline-start: 0;
  }
  .shortcuts {
    margin-inline-start: 10px;
    font-size: 13px;
    color: var(--hint);
  }
  button {
    justify-content: center;
    min-height: 44px;
    border-radius: 8px;
    cursor: pointer;
  }
  button:not(.pick) {
    padding: 0 12px;
  }
  button:focus-visible {
    outline: 2px solid var(--gold);
    outline-offset: 2px;
  }
  button:disabled {
    cursor: default;
  }
  button:enabled:hover {
    background: #2c3441;
  }
  .body {
    --stage: max(210px, calc(100dvh - 232px));
    margin: auto;
    padding: 16px 22px calc(14px + env(safe-area-inset-bottom));
  }
  .revealed {
    --stage: clamp(180px, 43dvh, 58vw);
  }
  .prompt {
    margin-bottom: 16px;
  }
  .prompt h3 {
    font-size: 21px;
    margin-bottom: 4px;
  }
  p {
    color: var(--hint);
  }
  .photos {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 16px;
  }
  .pane {
    position: relative;
    border-radius: 10px;
    background: #181d25;
    border: 1px solid var(--border);
  }
  .selected {
    border-color: var(--gold);
    color: var(--gold);
  }
  .pick {
    width: 100%;
    display: block;
  }
  .preview {
    position: relative;
    display: block;
    height: var(--stage);
    background: #080a0e;
    border-radius: 9px 9px 0 0;
    overflow: hidden;
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .loading {
    position: absolute;
    inset: 45% 0 auto;
    color: var(--hint);
  }
  .failure {
    display: grid;
    justify-items: center;
    align-content: center;
    height: calc(var(--stage) + 48px);
  }
  .caption {
    min-height: 48px;
    justify-content: center;
    font-weight: 600;
  }
  .revealed .caption {
    justify-content: start;
    padding: 0 12px;
    padding-inline-end: 55%;
  }
  .review {
    color: #8bd7ff;
    font-size: 13px;
    position: absolute;
    inset-inline-end: 2px;
    bottom: 2px;
    max-width: 55%;
  }
  section {
    margin: 12px auto 0;
    max-width: 1000px;
  }
  table {
    width: 100%;
    table-layout: fixed;
    font-variant-numeric: tabular-nums;
    font-size: 14px;
  }
  caption {
    font-size: 13px;
    color: var(--hint);
    padding-bottom: 4px;
  }
  th,
  td {
    overflow-wrap: anywhere;
    padding: 3px 6px;
    text-align: center;
  }
  th {
    color: var(--hint);
    font-size: 13px;
    font-weight: 500;
  }
  .changed {
    background: #1c2530;
  }
  .changed td {
    color: #8bd7ff;
    font-weight: 600;
  }
  .exercise {
    background: #181d25;
    border-radius: 10px;
    padding: 12px 16px;
    margin-top: 12px;
    text-align: start;
  }
  .exercise h3 {
    color: var(--gold);
    font-size: 14px;
    margin-bottom: 4px;
  }
  .exercise p {
    color: #dfe6f0;
    line-height: 1.6;
  }
  @media (max-width: 680px) {
    .shortcuts {
      display: none;
    }
    .photos {
      grid-template-columns: minmax(0, 1fr);
      gap: 10px;
    }
    .body {
      padding: 12px;
      padding-bottom: calc(16px + env(safe-area-inset-bottom));
      --stage: max(155px, calc(50dvh - 141px));
    }
    .revealed {
      --stage: max(150px, 24dvh);
    }
    .prompt {
      margin-bottom: 10px;
    }
    .prompt h3 {
      font-size: 18px;
    }
    .prompt p {
      font-size: 13px;
    }
  }
</style>
