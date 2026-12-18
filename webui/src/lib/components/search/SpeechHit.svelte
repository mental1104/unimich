<script lang="ts">
  import { fetchSpeechMatches, type SpeechMatches } from '#lib/queries/unified-search.query.ts';
  import { navigateToAsset } from '#lib/utils/asset-utils.ts';
  import { requestSpeechSeek } from '#lib/utils/speech-seek.ts';
  import type { AssetResponseDto } from '@immich/sdk';
  import { t } from 'svelte-i18n';

  let {
    asset,
    terms,
    hit,
  }: { asset: AssetResponseDto; terms: Parameters<typeof fetchSpeechMatches>[1]; hit: SpeechMatches } = $props();
  let dialog: HTMLDialogElement;
  let cues = $derived([...hit.cues]);
  let remaining = $derived(hit.total - hit.cues.length);
  let loading = $state(false);
  let failed = $state(false);
  function stamp(ms: number) {
    const s = Math.floor(ms / 1000);
    return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0');
  }
  function play(ms: number) {
    dialog?.close();
    requestSpeechSeek(asset.id, ms);
    void navigateToAsset(asset);
  }
  async function more() {
    if (loading || !remaining) return;
    loading = true;
    failed = false;
    try {
      const page = await fetchSpeechMatches(asset.id, terms, cues.at(-1)!.ordinal);
      cues = [...cues, ...(page.cues ?? [])];
      remaining = page.total - (page.cues?.length ?? 0);
    } catch {
      failed = true;
    } finally {
      loading = false;
    }
  }
</script>

<div class="absolute inset-x-0 bottom-0 z-10 flex bg-black/75 text-xs text-white">
  <button
    type="button"
    class="min-w-0 flex-1 truncate p-2 text-left hover:underline"
    title={hit.cues[0].text}
    onclick={() => play(hit.cues[0].startMs)}
    ><span class="mr-2 font-mono text-sky-200">{stamp(hit.cues[0].startMs)}</span>{hit.cues[0].text}</button
  >
  {#if hit.total > 1}
    <button
      type="button"
      class="px-2 hover:bg-white/20"
      aria-label={$t('videoSpeech.matches')}
      onclick={() => {
        dialog.showModal();
        if (cues.length === 1) void more();
      }}>+{hit.total - 1}</button
    >
  {/if}
</div>
<dialog
  bind:this={dialog}
  aria-label={$t('videoSpeech.matches')}
  class="m-auto max-h-[75vh] w-md max-w-[95vw] rounded-xl bg-white p-4 text-gray-900 backdrop:bg-black/60 dark:bg-gray-900 dark:text-white"
>
  <div class="mb-3 flex items-center justify-between">
    <strong>{$t('videoSpeech.matches')} · {hit.total}</strong><button
      type="button"
      class="p-2"
      onclick={() => dialog.close()}>{$t('close')}</button
    >
  </div>
  {#each cues as cue (cue.ordinal)}
    <button
      type="button"
      class="flex w-full gap-3 rounded-sm p-2 text-left hover:bg-gray-500/15"
      onclick={() => play(cue.startMs)}
      ><span class="font-mono text-blue-600 dark:text-blue-300">{stamp(cue.startMs)}</span>{cue.text}</button
    >
  {/each}
  {#if failed}<p role="alert">{$t('loading_search_results_failed')}</p>{/if}
  {#if remaining > 0}<button type="button" class="w-full p-2" disabled={loading} onclick={more}
      >{$t('load_more')}</button
    >{/if}
</dialog>
