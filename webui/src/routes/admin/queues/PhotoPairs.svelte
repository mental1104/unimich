<script lang="ts">
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { getBaseUrl } from '@immich/sdk';
  import { Button } from '@immich/ui';
  import { t } from 'svelte-i18n';

  type Pair = {
    first: string;
    second: string;
    firstName: string;
    secondName: string;
    reason: 'raw' | 'visual' | 'review';
  };
  type Preview = { checked: number; paired: number; candidates: number; items: Pair[] };
  let preview = $state<Preview>();
  let offset = $state(0);
  let busy = $state(false);
  let error = $state(false);
  let confirming = $state<Pair>();
  const url = getBaseUrl() + '/admin/fork/photo-pairs';

  async function load(start: number, pair?: Pair) {
    if (busy) return;
    busy = true;
    error = false;
    confirming = undefined;
    try {
      if (pair) {
        const response = await fetch(url + '/' + pair.first + '/' + pair.second, {
          method: 'POST',
          credentials: 'include',
        });
        if (!response.ok) throw new Error('Pair confirmation failed');
        preview = undefined;
      }
      const response = await fetch(url + '?offset=' + start, { credentials: 'include' });
      if (!response.ok) throw new Error('Pair preview failed');
      preview = await response.json();
      offset = start;
    } catch {
      error = true;
    } finally {
      busy = false;
    }
  }
</script>

<section class="space-y-3 border-y border-gray-200 py-3 dark:border-gray-700" aria-busy={busy}>
  <Button size="small" disabled={busy} onclick={() => load(0)}>{$t('photo_pairs.preview')}</Button>
  <p class="text-xs text-gray-600 dark:text-gray-300">{$t('photo_pairs.hint')}</p>
  {#if error}<p role="alert" class="text-red-600 dark:text-red-300">{$t('photo_pairs.error')}</p>{/if}
  {#if busy}<p role="status">{$t('loading')}</p>
  {:else if preview}
    <p class="text-xs font-medium">
      {$t('photo_pairs.counts', {
        values: { checked: preview.checked, paired: preview.paired, candidates: preview.candidates },
      })}
    </p>
    {#each preview.items as pair (pair.first + pair.second)}
      <div class="space-y-2 rounded-lg bg-subtle p-2">
        <div class="grid grid-cols-2 gap-2">
          {#each [{ id: pair.first, name: pair.firstName }, { id: pair.second, name: pair.secondName }] as item (item.id)}
            <a
              href={Route.viewAsset({ id: item.id })}
              target="_blank"
              rel="noreferrer"
              class="min-w-0 text-primary"
              title={item.name}
            >
              <img
                src={getAssetMediaUrl({ id: item.id })}
                alt=""
                loading="lazy"
                class="aspect-square w-full rounded-md bg-black/5 object-contain"
              />
              <span class="block truncate text-xs">{item.name}</span>
            </a>
          {/each}
        </div>
        {#if confirming === pair}
          <p>{$t('photo_pairs.confirm')}</p>
          <Button size="small" onclick={() => load(offset, pair)}>{$t('confirm')}</Button>
          <Button size="small" variant="ghost" onclick={() => (confirming = undefined)}>{$t('cancel')}</Button>
        {:else}
          <div class="flex items-center justify-between gap-2 text-xs">
            <span>{$t(`photo_pairs.${pair.reason}`)}</span>
            <Button size="small" variant="ghost" onclick={() => (confirming = pair)}>{$t('photo_pairs.pair')}</Button>
          </div>
        {/if}
      </div>
    {:else}
      <p>{$t('photo_pairs.empty')}</p>
    {/each}
    {#if offset > 0}<Button size="small" onclick={() => load(Math.max(0, offset - 40))}>{$t('previous')}</Button>{/if}
    {#if offset + preview.items.length < preview.candidates}<Button size="small" onclick={() => load(offset + 40)}
        >{$t('next')}</Button
      >{/if}
  {/if}
</section>
