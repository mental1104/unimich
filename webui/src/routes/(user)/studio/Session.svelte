<script lang="ts">
  import CompositionReview from '#lib/components/asset-viewer/CompositionReview.svelte';
  import { getStackPhotoDetails } from '#lib/queries/asset.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { studioFrameQuery } from '#lib/queries/framing.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { shuffle } from 'lodash-es';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import type { Item } from './work.ts';

  let {
    item,
    owner,
    closed,
    saved,
    record,
    close,
    failed,
  }: {
    item: Item;
    owner: string;
    closed: boolean;
    saved?: string;
    record: (value: string) => void;
    close: () => void;
    failed: boolean;
  } = $props();
  let dialog: HTMLDialogElement;
  let order = $state<string[]>([]),
    pick = $state(''),
    offset = $state(0),
    inspect = $state(false),
    zoom = $state(false);
  const group = $derived(item.ids.length > 1);
  const showing = $derived(order.slice(offset, offset + 4));
  const id = $derived(group ? pick : item.ids[0]);
  const details = createQuery(
    () => ({ ...getStackPhotoDetails(owner, id, ''), enabled: !!id }),
    () => queryClient,
  );
  const frame = createQuery(
    () => studioFrameQuery(owner, id),
    () => queryClient,
  );
  function restart() {
    order = shuffle(item.ids);
    pick = '';
    offset = 0;
    zoom = false;
    if (closed && saved && item.ids.includes(saved)) {
      pick = saved;
      offset = Math.floor(order.indexOf(saved) / 4) * 4;
    }
  }
  onMount(() => {
    restart();
    dialog.showModal();
    return () => dialog.close();
  });
  function keys(e: KeyboardEvent) {
    if (inspect || closed) return;
    if (group && Object.hasOwn(showing, Number(e.key) - 1)) pick = showing[Number(e.key) - 1];
  }
</script>

<svelte:window onkeydown={keys} />
<dialog
  bind:this={dialog}
  aria-label={$t(group ? 'studio.pick' : 'studio.review')}
  oncancel={(e) => {
    e.preventDefault();
    close();
  }}
>
  <div class="screen">
    <div class="tools">
      <button type="button" onclick={close}>← {$t('back')}</button><b>{$t(group ? 'studio.pick' : 'studio.review')}</b>
      {#if order.length > 4}<button type="button" disabled={!offset} onclick={() => (offset -= 4)}>←</button>{offset +
          1}–{offset + showing.length} / {order.length}<button
          type="button"
          disabled={offset + 4 >= order.length}
          onclick={() => (offset += 4)}>→</button
        >{/if}
      <button type="button" onclick={() => (zoom = !zoom)}>{zoom ? '1×' : '2×'}</button>
      {#if group && pick && !closed}<button type="button" onclick={restart}>{$t('studio.again')}</button>{/if}
      {#if id && details.data}<button type="button" onclick={() => (inspect = true)}
          >{$t('composition_review.title')}</button
        >{/if}
    </div>
    <div class="pictures" class:many={showing.length > 2} class:single={showing.length === 1}>
      {#each showing as photo, i (photo)}
        <button
          type="button"
          class:selected={group && photo === pick}
          disabled={!group || closed}
          onclick={() => (pick = photo)}
        >
          <img class:zoom src={getAssetMediaUrl({ id: photo, size: AssetMediaSize.Preview })} alt="" />
          {#if group}<span>{i + 1} · {photo === pick ? $t('studio.kept') : $t('studio.select')}</span>{/if}
        </button>
      {/each}
    </div>
    <div class="tools">
      {#if id}
        {#if details.isError}<button type="button" onclick={() => details.refetch()}>{$t('studio.failed')}</button>
        {:else if details.data}
          {const exif = $derived(details.data.exifInfo)}
          <span
            >{exif?.model ?? ''}
            {exif?.focalLength ? exif.focalLength + ' mm' : ''}
            {exif?.fNumber ? 'ƒ/' + exif.fNumber : ''}
            {exif?.iso ? 'ISO ' + exif.iso : ''}</span
          >
          {#if !frame.isPending && !frame.data?.analysis}<small>{$t('studio.noEvidence')}</small>{/if}
        {/if}
      {/if}
      {#if failed}<span role="alert">{$t('studio.local')}</span>{/if}
      {#if !closed}<button type="button" class="ms-auto" onclick={() => record('skip')}>{$t('studio.skip')}</button>
        <button type="button" class="confirm" disabled={!id} onclick={() => record(id)}
          >{$t(group ? 'studio.keep' : 'studio.seen')} →</button
        >{/if}
    </div>
  </div>
  {#if inspect && details.data}<CompositionReview
      asset={details.data}
      analysis={frame.data?.analysis}
      manual={frame.data?.manual}
      readOnly
      onclose={() => (inspect = false)}
    />{/if}
</dialog>

<style>
  dialog {
    margin: auto;
    width: 100vw;
    height: 100dvh;
    max-width: none;
    max-height: none;
    background: #101115;
    color: #f4f5f8;
  }
  .screen {
    height: 100%;
    display: flex;
    flex-direction: column;
  }
  .tools {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 12px 20px;
    flex-wrap: wrap;
    font-size: 14px;
  }
  .tools button {
    padding: 8px 14px;
    border-radius: 24px;
    background: #292c35;
  }
  .tools .confirm {
    background: #bdcdff;
    color: #19233c;
  }
  .tools button:disabled {
    opacity: 0.45;
  }
  .pictures {
    display: grid;
    flex: 1;
    min-height: 0;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-template-rows: minmax(0, 1fr);
    gap: 4px;
  }
  .pictures.many {
    grid-template-rows: repeat(2, minmax(0, 1fr));
  }
  .pictures.single {
    grid-template-columns: 1fr;
  }
  .pictures button {
    position: relative;
    overflow: hidden;
    background: #090a0b;
    min-height: 0;
  }
  .pictures .selected {
    outline: 2px solid #bdcdff;
    outline-offset: -2px;
  }
  img {
    height: 100%;
    width: 100%;
    object-fit: contain;
  }
  .zoom {
    transform: scale(2);
  }
  .pictures span {
    position: absolute;
    top: 10px;
    left: 12px;
    background: #101115bd;
    padding: 6px 12px;
    border-radius: 22px;
    font-size: 13px;
  }
  small {
    color: #c4cad6;
  }
</style>
