<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import {
    candidatesQuery,
    gearQuery,
    registerMutation,
    type Candidate,
    type Gear,
  } from '#lib/queries/photography.query.ts';
  import { createMutation, createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import { SvelteMap } from 'svelte/reactivity';

  let { owner, draft, close }: { owner: string; draft: Gear; close: () => void } = $props();
  const list = createQuery(
    () => candidatesQuery(owner),
    () => queryClient,
  );
  const save = createMutation(registerMutation, () => queryClient);
  const formats = ['full', 'aps', 'mft', 'medium', 'other'] as const;
  let selected = $state(draft.cameras.map((c) => ({ ...c, exclude: c.exclude ?? [] })));
  let search = $state('');
  const choices = $derived.by(() => {
    const models = new SvelteMap<string, Candidate>((list.data ?? []).map((c) => [c.model, c]));
    for (const c of draft.cameras) {
      if (!models.has(c.model)) models.set(c.model, { model: c.model, lenses: [], first: '', last: '', count: 0 });
    }
    const names = new Set(draft.cameras.map((c) => c.model));
    return [...models.values()]
      .filter((c) => c.model.toLowerCase().includes(search.trim().toLowerCase()))
      .sort((a, b) => Number(names.has(b.model)) - Number(names.has(a.model)));
  });
  function toggle(model: string) {
    const c = selected.find((x) => x.model === model);
    if (c) {
      selected = selected.filter((x) => x !== c);
      return;
    }
    const old = draft.cameras.find((x) => x.model === model);
    selected.push({ model, ...old, exclude: [...(old?.exclude ?? [])] });
  }
  const invalid = $derived(selected.some((c) => c.to && c.from && c.from > c.to));
  const conflict = $derived(save.error?.message.endsWith('409'));
  async function submit() {
    if (save.isPending || invalid || conflict) return;
    const gear = await save.mutateAsync([{ revision: draft.revision, cameras: selected }]).catch(() => undefined);
    if (gear) {
      const key = gearQuery(owner).queryKey;
      await queryClient.cancelQueries({ queryKey: key });
      queryClient.setQueryData(key, gear);
      close();
    } else if (save.error?.message.endsWith('409'))
      void queryClient.invalidateQueries({ queryKey: gearQuery(owner).queryKey });
  }
</script>

<section class="mx-auto max-w-3xl px-3 pb-14">
  <h2 class="text-2xl font-semibold">{$t('gear.manage')}</h2>
  <p class="mt-2 text-sm/6 opacity-75">{$t('gear.rules')}</p>
  <div class="sticky top-0 z-10 mt-3 flex flex-wrap items-center gap-2 bg-white py-3 text-sm dark:bg-immich-dark-bg">
    <input
      class="min-w-36 flex-1"
      type="search"
      placeholder={$t('gear.search')}
      aria-label={$t('gear.search')}
      bind:value={search}
    />
    <button type="button" class="px-2 text-primary" disabled={save.isPending} onclick={close}>{$t('cancel')}</button>
    <button
      type="button"
      data-testid="save-gear"
      disabled={save.isPending || invalid || conflict || (draft.cameras.length === 0 && selected.length === 0)}
      onclick={submit}
      class="rounded-full bg-primary px-4 py-2 text-light disabled:opacity-45 dark:text-immich-dark-gray"
      >{$t('save')} · {selected.length}</button
    >
    {#if invalid || save.isError}<p role="alert" class="w-full text-red-500">
        {$t(invalid ? 'photography_research.invalid' : conflict ? 'gear.conflict' : 'gear.failed')}
      </p>{/if}
  </div>
  {#if list.isPending}<p class="my-8 text-center">{$t('loading')}</p>
  {:else if list.isError}<button type="button" class="my-4 text-primary" onclick={() => list.refetch()}
      >{$t('retry')}</button
    >{/if}
  {#each choices as item (item.model)}
    {const camera = $derived(selected.find((c) => c.model === item.model))}
    <div class="border-b border-current/10 py-2">
      <label class="flex cursor-pointer items-center gap-4 rounded-xl p-3 hover:bg-subtle">
        <input type="checkbox" checked={!!camera} onchange={() => toggle(item.model)} disabled={save.isPending} />
        <span class="flex-1 font-medium break-all"
          >{item.model}
          {#if item.first}<span class="mt-1 block text-xs font-normal opacity-65">{item.first} – {item.last}</span
            >{/if}</span
        >
        <span class="text-sm tabular-nums opacity-75">{item.count.toLocaleString()}</span>
      </label>
      {#if camera}
        <details class="mb-2 ml-10 rounded-xl bg-subtle px-4 py-3 text-sm">
          <summary class="cursor-pointer text-primary">{$t('gear.options')}</summary>
          <div class="my-4 grid gap-3 sm:grid-cols-2">
            <label>{$t('gear.alias')}<input maxlength="32" bind:value={camera.name} /></label>
            <label
              >{$t('gear.format')}<select bind:value={camera.format}
                ><option value="">—</option>{#each formats as f (f)}<option value={f}>{$t(`gear.${f}`)}</option
                  >{/each}</select
              ></label
            >
            <label>{$t('gear.from')}<input type="date" bind:value={camera.from} /></label>
            <label>{$t('gear.to')}<input type="date" bind:value={camera.to} /></label>
          </div>
          {#if item.lenses.length || camera.exclude.length}
            <p class="mb-2">{$t('gear.exclude')}</p>
            {#each [...new Set([...item.lenses, ...camera.exclude])] as lens (lens)}
              <label class="flex items-center gap-2 py-1 break-all"
                ><input
                  type="checkbox"
                  checked={camera.exclude.includes(lens)}
                  onchange={() => {
                    camera.exclude = camera.exclude.includes(lens)
                      ? camera.exclude.filter((l) => l !== lens)
                      : [...camera.exclude, lens];
                  }}
                />{lens}</label
              >
            {/each}{/if}
        </details>
      {/if}
    </div>
  {:else}
    {#if list.isSuccess}<p class="mt-12 text-center opacity-70">
        {$t(search ? 'nothing_here_yet' : 'gear.noCamera')}
      </p>{/if}
  {/each}
</section>

<style>
  input:not([type='checkbox']),
  select {
    display: block;
    width: 100%;
    max-width: 100%;
    border: 1px solid color-mix(in srgb, currentColor 18%, transparent);
    border-radius: 10px;
    padding: 8px 12px;
    background: transparent;
  }
  input[type='checkbox'] {
    width: 18px;
    height: 18px;
    flex-shrink: 0;
  }
</style>
