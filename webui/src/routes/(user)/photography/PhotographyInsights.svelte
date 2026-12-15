<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { gearQuery, type Gear } from '#lib/queries/photography.query.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import GearDashboard from './GearDashboard.svelte';
  import GearEditor from './GearEditor.svelte';

  let { portrait = false }: { portrait?: boolean } = $props();
  const owner = $derived(authManager.user.id);
  const gear = createQuery(
    () => gearQuery(owner),
    () => queryClient,
  );
  let draft = $state<Gear>();
  function edit() {
    if (gear.data) draft = $state.snapshot(gear.data);
  }
</script>

{#if draft}
  <GearEditor
    {draft}
    {owner}
    close={() => {
      draft = undefined;
    }}
  />
{:else if gear.isError}
  <button type="button" class="m-6 text-primary" onclick={() => gear.refetch()}>{$t('retry')}</button>
{:else if !gear.data}
  <p class="p-10 text-center">{$t('loading')}</p>
{:else if gear.data.cameras.length === 0}
  <section class="mx-auto flex min-h-[60vh] max-w-lg flex-col items-center justify-center px-6 pb-10 text-center">
    <svg viewBox="0 0 300 174" aria-hidden="true" class="w-64 max-w-full text-primary">
      <g fill="none" stroke="currentColor">
        <circle cx="150" cy="87" r="82" opacity=".09" fill="currentColor" stroke="none" />
        <circle cx="150" cy="87" r="71" stroke-dasharray="1 5" opacity=".45" />
        <path d="M45 50V33h17m176 0h17v17M45 124v17h17m176 0h17v-17" opacity=".6" stroke-width="2" />
        <g stroke-width="2.5" stroke-linejoin="round">
          <path d="M94 60h29l10-14h34l10 14h29q9 0 9 9v48q0 9-9 9H94q-9 0-9-9V69q0-9 9-9Z" />
          <path d="M95 59v-6h16v6m-26 18h19v49m90-49h21m-21 0v49" opacity=".55" />
          <circle cx="150" cy="91" r="32" /><circle cx="150" cy="91" r="25" fill="currentColor" fill-opacity=".12" />
          {#each [0, 60, 120, 180, 240, 300] as angle (angle)}<path
              d="M125 91h19l6-10"
              transform={'rotate(' + angle + ' 150 91)'}
            />{/each}
        </g></g
      ><circle cx="186" cy="69" r="3" fill="#ed9451" />
    </svg>
    <h2 class="mt-5 text-2xl font-semibold tracking-tight md:text-3xl">{$t('gear.start')}</h2>
    <p class="mt-4 max-w-sm leading-7 opacity-75">{$t(portrait ? 'photoStudy.portraitHint' : 'gear.intro')}</p>
    <button
      type="button"
      data-testid="enroll"
      class="mt-7 rounded-full bg-primary px-7 py-3 font-semibold text-light hover:opacity-90 dark:text-immich-dark-gray"
      onclick={edit}>＋ {$t('gear.enroll')}</button
    >
    <p class="mt-5 text-sm opacity-65">{$t('gear.privacy')}</p>
  </section>
{:else}
  {#key gear.data.revision}<GearDashboard
      {portrait}
      {owner}
      gear={gear.data}
      {edit}
      reload={() => gear.refetch()}
    />{/key}
{/if}
