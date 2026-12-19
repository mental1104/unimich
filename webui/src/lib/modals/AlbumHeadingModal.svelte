<script lang="ts">
  import { albumCategoryMutation } from '#lib/queries/album-category.query.ts';
  import { executeMutation } from '#lib/queries/client.ts';
  import { Button, Field, Input, Modal, ModalBody } from '@immich/ui';
  import { t } from 'svelte-i18n';

  interface Props {
    groupName?: string;
    savePeople?: (title: string) => Promise<void>;
    label: string;
    keys: string[];
    choices: string[];
    headings: Record<string, string>;
    editing: boolean;
    onClose: (saved?: boolean) => void;
  }
  const { savePeople, groupName, label, keys, choices, headings, editing, onClose }: Props = $props();
  const current = new Set(keys.map((key) => headings[key] ?? ''));
  const initial = current.size === 1 ? (headings[keys[0]] ?? '') : '';
  const canClear = current.size > 1 || !!initial;
  let title = $state(initial);
  let busy = $state(false);
  let failed = $state(false);
  const tooMany = !savePeople && keys.length > 1000;
  async function save(heading: string) {
    if (busy || tooMany || (current.size === 1 && heading === initial)) return;
    busy = true;
    failed = false;
    try {
      if (savePeople) {
        try {
          await savePeople(heading);
          onClose(true);
        } catch {
          failed = true;
        }
        return;
      }
      if (groupName === undefined) return;
      await executeMutation(albumCategoryMutation, [{ method: 'PUT', groupName, keys, heading }], {
        onSuccess: () => onClose(true),
        onError: () => {
          failed = true;
        },
      });
    } finally {
      busy = false;
    }
  }
</script>

<Modal
  size="small"
  title={$t(
    savePeople
      ? editing
        ? 'people_heading_edit'
        : 'people_heading_set'
      : editing
        ? 'album_heading_edit'
        : 'album_heading_set',
  )}
  onClose={() => {
    if (!busy) onClose();
  }}
>
  <ModalBody>
    <form
      class="flex flex-col gap-4 p-5"
      onsubmit={(event) => {
        event.preventDefault();
        if (title.trim()) void save(title.trim());
      }}
    >
      <div class="space-y-1">
        <p class="font-medium wrap-anywhere">
          {savePeople
            ? $t(editing ? 'people_heading_section' : 'people_heading_selection', { values: { count: keys.length } })
            : $t(editing ? 'album_heading_section' : 'album_heading_selection', {
                values: { group: label, count: keys.length },
              })}
        </p>
        <p class="text-sm text-gray-600 dark:text-gray-300">
          {$t(savePeople ? 'people_heading_hint' : 'album_heading_hint')}
        </p>
      </div>
      <Field label={$t(savePeople ? 'people_heading_name' : 'album_heading_name')}>
        <Input
          required
          maxlength={60}
          placeholder={$t(savePeople ? 'people_heading_placeholder' : 'album_heading_placeholder')}
          bind:value={title}
          disabled={busy || tooMany}
        />
      </Field>
      {#if choices.length}
        <div class="flex max-h-36 flex-wrap gap-2 overflow-y-auto">
          {#each choices as choice (choice)}
            <button
              type="button"
              disabled={busy || tooMany}
              aria-pressed={title.trim() === choice}
              class="max-w-full truncate rounded-full bg-subtle px-3 py-1 text-sm hover:text-immich-primary aria-pressed:bg-immich-primary/10 aria-pressed:text-immich-primary dark:hover:text-immich-dark-primary dark:aria-pressed:text-immich-dark-primary"
              onclick={() => (title = choice)}>{choice}</button
            >
          {/each}
        </div>
      {/if}
      {#if tooMany || failed}<p role="alert" class="text-sm text-danger">
          {$t(savePeople ? 'errors.unable_to_save_settings' : tooMany ? 'album_heading_limit' : 'album_heading_failed')}
        </p>{/if}
      <div class="flex flex-wrap items-center justify-end gap-2">
        {#if canClear}<div class="me-auto">
            <Button size="small" variant="ghost" disabled={busy || tooMany} onclick={() => save('')}
              >{$t(savePeople ? 'people_heading_clear' : 'album_heading_clear')}</Button
            >
          </div>{/if}
        <Button variant="ghost" disabled={busy} onclick={() => onClose()}>{$t('cancel')}</Button>
        <Button type="submit" disabled={busy || tooMany || !title.trim() || title.trim() === initial}
          >{$t('save')}</Button
        >
      </div>
    </form>
  </ModalBody>
</Modal>
