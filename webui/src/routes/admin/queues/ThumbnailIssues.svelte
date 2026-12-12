<script lang="ts">
  import { getBaseUrl } from '@immich/sdk';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';

  let { ingest = false }: { ingest?: boolean } = $props();
  type Issue = { id: string; path: string; status: string; reason: string; attempts: number; last: string | null };
  let rows = $state<Issue[]>([]);
  let busy = $state(false);
  let failed = $state(false);
  let accepted = $state<number>();
  let cursor = $state('');
  const url = getBaseUrl() + '/fork/thumbnail-issues';
  const retryable = $derived(rows.filter((row) => row.status === 'failed'));
  const controls = 'rounded-lg border px-2 py-1 text-primary disabled:opacity-40';
  async function load(after = '', ids?: string[]) {
    if (busy) return;
    busy = true;
    failed = false;
    accepted = undefined;
    try {
      if (ids) {
        const result = await fetch(url + '/retry', {
          method: 'POST',
          credentials: 'include',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ ids }),
        });
        if (!result.ok) throw new Error('Retry failed');
        const payload = await result.json();
        accepted = payload.accepted;
      }
      const response = await fetch(url + '?after=' + encodeURIComponent(after) + (ingest ? '&scope=ingest' : ''), {
        credentials: 'include',
        cache: 'no-store',
      });
      if (!response.ok) throw new Error('Unable to load issues');
      rows = await response.json();
      cursor = after;
    } catch {
      failed = true;
    } finally {
      busy = false;
    }
  }
  onMount(() => {
    void load();
  });
</script>

<section class="flex flex-col gap-2 text-sm">
  <h3 class="font-semibold">{$t(ingest ? 'pipeline.ingest_issues' : 'pipeline.thumbnail_issues')} · {rows.length}</h3>
  <div class="flex flex-wrap gap-2">
    <button type="button" class={controls} disabled={busy} onclick={() => void load()}>{$t('refresh')}</button>
    {#if retryable.length}<button
        type="button"
        class={controls}
        disabled={busy}
        onclick={() =>
          void load(
            cursor,
            retryable.map((row) => row.id),
          )}>{$t('pipeline.retry_page')} ({retryable.length})</button
      >{/if}
    {#if rows.length === 100}<button
        type="button"
        class={controls}
        disabled={busy}
        onclick={() => void load(rows[99].id)}>{$t('next')}</button
      >{/if}
  </div>
  {#if failed}<p role="alert" class="text-red-600">{$t('error')}</p>{:else if busy}<p role="status">
      {$t('loading')}
    </p>{:else if accepted !== undefined}<p role="status">
      {$t('pipeline.accepted_count', { values: { count: accepted } })}
    </p>{/if}
  <ul class="max-h-80 divide-y overflow-y-auto">
    {#each rows as row (row.id)}
      <li class="space-y-1 py-2">
        <p class="break-all">{row.path}</p>
        <p class={row.status === 'failed' ? 'text-red-600' : 'text-amber-700 dark:text-amber-300'}>
          {row.reason === 'no-media-streams'
            ? $t(ingest ? 'pipeline.ingest_empty' : 'pipeline.no_streams')
            : row.reason || $t('pipeline.not_started')}
        </p>
        {#if !ingest}<div class="flex items-center justify-between gap-1">
            <span class="text-xs"
              >{$t('pipeline.attempt_count', { values: { count: row.attempts } })} · {row.last
                ? new Date(row.last).toLocaleString()
                : '—'}</span
            >
            <button type="button" class={controls} disabled={busy} onclick={() => void load(cursor, [row.id])}
              >{$t('retry')}</button
            >
          </div>{/if}
      </li>
    {/each}
  </ul>
</section>
