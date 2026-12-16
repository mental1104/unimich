<script lang="ts">
  import AlbumCover from '#lib/components/album-page/AlbumCover.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { getAllAlbumsQuery } from '#lib/queries/album.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { studioGroups, studioPhotos } from '#lib/queries/studio.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import Session from './Session.svelte';
  import { empty, groupsFor, progress, type Item, type Work } from './work.ts';

  const owner = $derived(authManager.user.id);
  const albums = createQuery(
    () => getAllAlbumsQuery(),
    () => queryClient,
  );
  const album = $derived(albums.data?.find((a) => a.id === page.url.searchParams.get('album')));
  const albumId = $derived(album?.id ?? '');
  const picking = $derived(page.url.searchParams.get('goal') === 'pick');
  let search = $state(''),
    limit = $state(36),
    active = $state.raw<Item>(),
    failed = $state(false);
  const storage = $derived('studio.v1.' + owner + '.');
  function read(key: string): Work {
    try {
      const value = JSON.parse(localStorage.getItem(key) ?? 'null');
      if (value?.results && typeof value.note === 'string') return value;
    } catch {
      /* 本机存储不可用时仍允许浏览。 */
    }
    return empty();
  }
  let updated = $state(0);
  function history(id: string, pick: boolean, _: number) {
    return read(storage + id + (pick ? '.pick' : '.review'));
  }
  const visible = $derived(
    (albums.data ?? [])
      .filter((a) => a.albumName.toLowerCase().includes(search.trim().toLowerCase()))
      .map((a) => ({ a, work: [history(a.id, false, updated), history(a.id, true, updated)] }))
      .sort(
        (a, b) => Number(b.work.some((w) => w.count && !w.closed)) - Number(a.work.some((w) => w.count && !w.closed)),
      ),
  );
  const photos = createQuery(
    () => studioPhotos(owner, albumId),
    () => queryClient,
  );
  const ids = $derived(photos.data ?? []);
  const groups = createQuery(
    () => studioGroups(owner, albumId, ids, picking),
    () => queryClient,
  );
  const items = $derived(picking ? groupsFor(ids, groups.data ?? []) : ids.map((id) => ({ key: id, ids: [id] })));
  const key = $derived(storage + albumId + (picking ? '.pick' : '.review'));
  const work = $derived(history(albumId, picking, updated));
  const info = $derived(progress(items, work));
  const loading = $derived(photos.isPending || (picking && ids.length > 1 && groups.isPending));
  function save(value: Work) {
    try {
      localStorage.setItem(key, JSON.stringify(value));
      updated++;
      failed = false;
      return true;
    } catch {
      failed = true;
      return false;
    }
  }
  function record(value: string) {
    if (!active || work.closed) return;
    const results = Object.fromEntries(
      items.filter((item) => Object.hasOwn(work.results, item.key)).map((item) => [item.key, work.results[item.key]]),
    );
    results[active.key] = value;
    if (save({ ...work, results, count: items.length })) active = info.pending[0];
  }
  function reset() {
    active = undefined;
    limit = 36;
    failed = false;
  }
  $effect(() => {
    void page.url.search;
    reset();
  });
</script>

<svelte:window
  onstorage={(event) => {
    if (event.key?.startsWith(storage)) updated++;
  }}
/>
<UserPageLayout title={$t('studio.title')}>
  <div class="mx-auto max-w-[1560px] px-4 py-5 lg:px-9">
    <div class="flex flex-wrap items-center gap-4">
      {#if album}<a href={Route.studio()} class="text-primary">← {$t('albums')}</a>{/if}
      <h1 class="text-2xl font-semibold">{album?.albumName ?? $t('studio.albums')}</h1>
      <a
        class="ms-auto rounded-full bg-primary/10 px-5 py-2 text-primary"
        data-testid="studio-analysis"
        href={Route.photography()}>{$t('photography_research.entry')} →</a
      >
    </div>
    {#if albums.isPending}<p>{$t('loading')}</p>
    {:else if albums.isError}<button type="button" onclick={() => albums.refetch()}>{$t('studio.failed')}</button>
    {:else if !album}
      <div class="my-6 flex flex-wrap items-center gap-4">
        <p class="text-sm opacity-75">{$t('studio.intro')}</p>
        <input
          class="ms-auto rounded-full bg-subtle px-5 py-2"
          type="search"
          placeholder={$t('studio.search')}
          aria-label={$t('studio.search')}
          bind:value={search}
        />
      </div>
      <div class="grid gap-6 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
        {#each visible.slice(0, limit) as row (row.a.id)}
          <div class="min-w-0">
            <a href={Route.studio(row.a.id)} class="group min-w-0" data-testid="studio-album">
              <div class="aspect-4/3 overflow-hidden rounded-xl bg-subtle">
                <AlbumCover album={row.a} class="size-full object-cover transition group-hover:scale-105" />
              </div>
              <h2 class="mt-3 truncate font-semibold">{row.a.albumName}</h2></a
            >
            <div class="mt-1 flex flex-wrap gap-x-4 text-sm opacity-75">
              {#each row.work as w, i (i)}<a class="py-2 hover:text-primary" href={Route.studio(row.a.id, i === 1)}
                  >{i ? $t('studio.pick') : $t('studio.review')} · {w.closed
                    ? $t('studio.done')
                    : w.count
                      ? Object.keys(w.results).length + ' / ' + w.count
                      : $t('studio.idle')}</a
                >{/each}
            </div>
          </div>
        {:else}<p>{$t('studio.empty')}</p>{/each}
      </div>
    {:else}
      <div class="my-5 flex gap-2">
        {#each [false, true] as pick (pick)}<a
            class="rounded-full px-4 py-2 hover:bg-subtle aria-[current=page]:bg-primary/10 aria-[current=page]:text-primary"
            aria-current={picking === pick ? 'page' : undefined}
            href={Route.studio(albumId, pick)}>{pick ? $t('studio.pick') : $t('studio.review')}</a
          >{/each}
      </div>
      <p class="mb-4 text-sm opacity-75">{picking ? $t('studio.pickHelp') : $t('studio.reviewHelp')}</p>
      {#if loading}<p>{$t('loading')}</p>
      {:else if photos.isError || (picking && groups.isError)}<button
          type="button"
          onclick={() => (photos.isError ? photos.refetch() : groups.refetch())}>{$t('studio.failed')}</button
        >
      {:else}
        {#if info.changed}<p role="status">{$t('studio.changed')}</p>{/if}
        {#if items.length || work.closed}
          <div class="mb-5 flex flex-wrap items-center gap-4">
            <b>{$t(`studio.${info.status}`)} · {info.done} / {items.length}</b>
            {#if work.closed}<p>{work.note}</p>
            {:else}<input
                class="min-w-44 flex-1 rounded-lg bg-subtle px-4 py-3"
                aria-label={$t('studio.notes')}
                placeholder={$t('studio.notes')}
                maxlength="300"
                value={work.note}
                oninput={(e) => save({ ...work, note: e.currentTarget.value })}
              />{/if}
            <button
              type="button"
              class="ms-auto rounded-full bg-primary px-5 py-2 text-white dark:text-black"
              data-testid="studio-next"
              onclick={() => {
                if (work.closed || info.ready) save({ ...work, closed: !work.closed, count: items.length });
                else active = info.pending[0];
              }}>{work.closed ? $t('studio.reopen') : info.ready ? $t('studio.finish') : $t('studio.next')}</button
            >
          </div>
        {/if}
        <div class="grid grid-cols-2 gap-x-3 gap-y-5 md:grid-cols-3 xl:grid-cols-4 2xl:grid-cols-5">
          {#each items.slice(0, limit) as item, i (item.key)}
            {const result = $derived(work.results[item.key])}
            <button type="button" data-testid="studio-item" onclick={() => (active = item)}>
              <img
                class="aspect-4/3 w-full rounded-lg bg-subtle object-cover"
                loading="lazy"
                src={getAssetMediaUrl({ id: item.ids.includes(result) ? result : item.ids[0] })}
                alt=""
              />
              <span class="mt-2 flex justify-between text-sm"
                ><span>{i + 1}{picking ? ' · ' + item.ids.length + '×' : ''}</span><span class="text-primary"
                  >{result === 'skip'
                    ? $t('studio.skipped')
                    : result
                      ? picking
                        ? $t('studio.kept')
                        : $t('studio.seen')
                      : $t('studio.pending')}</span
                ></span
              >
            </button>
          {:else}<p class="col-span-full">{$t(picking ? 'studio.noGroups' : 'studio.empty')}</p>{/each}
        </div>
        {#if active}{#key active.key}<Session
              item={active}
              {owner}
              closed={work.closed}
              saved={work.results[active.key]}
              {record}
              {failed}
              close={() => (active = undefined)}
            />{/key}{/if}
      {/if}
    {/if}
    {#if failed && !active}<p role="alert">{$t('studio.local')}</p>{/if}
    {#if (album ? items.length : visible.length) > limit}<button
        class="my-5 w-full rounded-lg bg-subtle p-3"
        type="button"
        onclick={() => (limit += 36)}>{$t('studio.more')}</button
      >{/if}
  </div>
</UserPageLayout>
