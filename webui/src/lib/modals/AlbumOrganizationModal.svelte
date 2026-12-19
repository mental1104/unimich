<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import type { AlbumCategoryState } from '#lib/queries/album-category.query.ts';
  import { organizationQuery, saveOrganization, type Organization } from '#lib/queries/album-organization.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { groupPath, type DirectoryAlbum } from '#lib/utils/album-directory.ts';
  import { Button, Modal, ModalBody } from '@immich/ui';
  import { createQuery } from '@tanstack/svelte-query';
  import { untrack } from 'svelte';
  import { t } from 'svelte-i18n';

  type Props = {
    albums: DirectoryAlbum[];
    directory: AlbumCategoryState;
    groupNames: string[];
    initialGroup: string | null;
    onClose: () => void;
  };
  const { albums, directory, groupNames, initialGroup, onClose }: Props = $props();
  const user = authManager.user.id;
  const settings = createQuery(organizationQuery, () => queryClient);
  let group = $state(untrack(() => initialGroup ?? groupNames.find(Boolean) ?? ''));
  let search = $state('');
  let patch = $state<Organization>({});
  let busy = $state(false);
  let failed = $state(false);
  const values = $derived({ ...settings.data, ...patch });
  const enabled = $derived(values['group:' + group] !== 'false');
  const members = $derived(
    albums
      .filter(
        (a) =>
          (a.customGroupName?.trim() || '') === group &&
          a.albumName.toLowerCase().includes(search.trim().toLowerCase()),
      )
      .sort((a, b) => a.albumName.localeCompare(b.albumName)),
  );
  async function save() {
    busy = true;
    failed = false;
    try {
      await saveOrganization(user, patch);
      onClose();
    } catch {
      failed = true;
    } finally {
      busy = false;
    }
  }
</script>

<Modal title={$t('album_organization')} size="medium" {onClose}>
  <ModalBody>
    {#if settings.isPending}
      <p>{$t('loading')}</p>
    {:else if settings.isError}
      <Button onclick={() => settings.refetch()}>{$t('retry')}</Button>
    {:else}
      <p class="mb-4 text-sm text-subtle">{$t('album_organization_help')}</p>
      <fieldset disabled={busy} class="flex min-w-0 flex-col gap-3">
        <select
          aria-label={$t('album_organization_group')}
          class="w-full rounded-lg border bg-transparent p-2"
          value={group}
          onchange={(event) => {
            group = event.currentTarget.value;
            search = '';
          }}
        >
          {#each groupNames as name (name)}
            <option value={name}
              >{groupPath(directory, name, $t('album_category_default')) || $t('ungrouped')}{name &&
              values['group:' + name] === 'false'
                ? ' · ' + $t('album_organization_off')
                : ''}</option
            >
          {/each}
        </select>
        {#if group}
          <label class="flex items-center justify-between gap-4 rounded-lg bg-subtle p-3 font-medium">
            {$t('album_organization_default')}
            <input
              type="checkbox"
              class="size-5 accent-primary"
              checked={enabled}
              onchange={(event) => (patch['group:' + group] = String(event.currentTarget.checked))}
            />
          </label>
        {/if}
        <input
          type="search"
          class="rounded-lg border bg-transparent p-2 text-sm"
          placeholder={$t('search')}
          aria-label={$t('search')}
          bind:value={search}
        />
        <div class="max-h-[40vh] overflow-y-auto">
          {#each members as album (album.id)}
            {const key = 'preset' in album ? album.id : 'album:' + album.id}
            <label class="flex items-center justify-between gap-2 border-b border-subtle py-2 text-sm">
              <span class="min-w-0 wrap-break-word">{album.albumName}</span>
              <select
                class="max-w-3/5 rounded-lg border bg-transparent p-2"
                aria-label={album.albumName}
                value={values[key] ?? 'inherit'}
                onchange={(event) => (patch[key] = event.currentTarget.value)}
              >
                <option value="inherit"
                  >{$t('album_organization_inherit')} · {enabled
                    ? $t('album_organization_on')
                    : $t('album_organization_off')}</option
                >
                <option value="true">{$t('album_organization_on')}</option>
                <option value="false">{$t('album_organization_off')}</option>
              </select>
            </label>
          {:else}
            <p class="py-3 text-sm text-subtle">{$t('no_results')}</p>
          {/each}
        </div>
        {#if failed}<p role="alert">{$t('errors.something_went_wrong')}</p>{/if}
        <div class="flex justify-end gap-2">
          <Button variant="ghost" onclick={onClose}>{$t('cancel')}</Button>
          <Button disabled={busy || Object.keys(patch).length === 0} onclick={save}>{$t('save')}</Button>
        </div>
      </fieldset>
    {/if}
  </ModalBody>
</Modal>
