<script lang="ts">
  import { handleUpdatePersonName } from '#lib/services/person.service.ts';
  import type { PersonResponseDto } from '@immich/sdk';
  import { tick } from 'svelte';
  import { t } from 'svelte-i18n';

  const {
    person,
    label,
    href,
    hideNames,
  }: {
    person: PersonResponseDto;
    label: string;
    href: string;
    hideNames: boolean;
  } = $props();

  let draft = $state<string>();
  let saving = $state(false);
  let input = $state<HTMLInputElement>();
  const action = $derived($t(person.name ? 'edit_name' : 'add_a_name'));

  async function edit() {
    draft = person.name ?? '';
    await tick();
    input?.select();
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    const name = draft?.trim();
    if (saving || !name || name === person.name) return;
    saving = true;
    try {
      if (await handleUpdatePersonName({ id: person.id, name }, { notify: true })) draft = undefined;
    } finally {
      saving = false;
    }
  }
</script>

{#if draft === undefined}
  <div class="flex flex-wrap items-center gap-x-3">
    <a class="min-w-0 truncate font-semibold text-immich-primary dark:text-immich-dark-primary" {href}>{label} ↗</a>
    {#if !hideNames}
      <button
        type="button"
        class="text-sm font-medium text-immich-primary hover:underline dark:text-immich-dark-primary"
        onclick={edit}>{action}</button
      >
    {/if}
  </div>
{:else}
  <form class="flex flex-wrap items-center gap-2" onsubmit={save}>
    <input
      class="min-w-0 flex-1 basis-24 rounded-lg border px-2 py-1"
      aria-label={action}
      placeholder={$t('add_a_name')}
      bind:this={input}
      bind:value={draft}
      disabled={saving}
      onkeydown={(event) => {
        if (event.key === 'Escape' && !event.isComposing) {
          event.stopPropagation();
          draft = undefined;
        }
      }}
    />
    <button
      type="submit"
      class="text-sm font-medium text-immich-primary disabled:opacity-40 dark:text-immich-dark-primary"
      disabled={saving || !draft.trim() || draft.trim() === person.name}>{$t('save')}</button
    >
    <button type="button" class="text-sm" disabled={saving} onclick={() => (draft = undefined)}>{$t('cancel')}</button>
  </form>
{/if}
