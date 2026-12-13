<script lang="ts">
  import { albumCategoryMutation, type AlbumCategoryState } from '#lib/queries/album-category.query.ts';
  import { executeMutation } from '#lib/queries/client.ts';
  import {
    moveSmartAlbumsMutation,
    resolveAlbumFolder,
    searchFolderMutation,
    type SearchPresetFolder,
  } from '#lib/queries/search-preset.query.ts';
  import type { GroupTarget } from '#lib/services/album-group.service.ts';
  import { handleUpdateAlbumsCustomGroup, isAlbumEditor } from '#lib/services/album.service.ts';
  import { availableGroupKey, categoryFor, groupLabel, type DirectoryAlbum } from '#lib/utils/album-directory.ts';
  import { Button, Field, Input, Modal, ModalBody } from '@immich/ui';
  import { t } from 'svelte-i18n';

  type Props = {
    target: GroupTarget;
    members: DirectoryAlbum[];
    folders: SearchPresetFolder[];
    names: string[];
    directory: AlbumCategoryState;
    onClose: (result?: { group: string | null; category: string }) => void;
  };
  const { target, members, folders, names, directory, onClose }: Props = $props();
  const source =
    target.action === 'create'
      ? ''
      : target.action === 'album'
        ? members[0].customGroupName?.trim() || ''
        : target.name;
  const parent = target.action === 'create' ? target.category : categoryFor(directory, source);
  const folder = folders.find((item) => item.name.trim() === source);
  const regular = members.filter((item) => 'albumUsers' in item);
  const readOnly = target.action !== 'move' && regular.some((item) => !isAlbumEditor(item));
  const categories = $derived([{ id: '', name: $t('album_category_default') }, ...directory.categories]);
  const moving = target.action === 'album' || target.action === 'move';
  const title = $derived(
    $t(
      target.action === 'create'
        ? 'album_group_new'
        : moving
          ? 'album_move_category'
          : target.action === 'rename'
            ? 'rename'
            : 'delete',
    ),
  );
  let category = $state(parent);
  const sourceLabel = groupLabel(directory, source);
  let name = $state(target.action === 'rename' ? sourceLabel : source);
  let create = $state(false);
  let busy = $state(false);
  let failed = $state(false);
  const choices = $derived([...new Set([...names, ''])].filter((item) => categoryFor(directory, item) === category));
  const needsName = $derived(target.action === 'create' || target.action === 'rename' || create);
  const duplicate = $derived(
    (needsName || target.action === 'move') &&
      names.some(
        (key) =>
          (target.action === 'album' || key !== source) &&
          categoryFor(directory, key) === category &&
          groupLabel(directory, key) === (target.action === 'move' ? sourceLabel : name.trim()),
      ),
  );
  const next = $derived(target.action === 'delete' ? '' : needsName ? availableGroupKey(names, name.trim()) : name);
  const invalid = $derived(
    readOnly ||
      busy ||
      failed ||
      duplicate ||
      (needsName && !name.trim()) ||
      (target.action === 'move'
        ? parent === category
        : target.action === 'rename'
          ? name.trim() === sourceLabel
          : target.action === 'album' && !create && name === source),
  );

  function selectCategory(id: string) {
    category = id;
    if (target.action !== 'album') return;
    create = choices.length === 0;
    name = choices[0] ?? categories.find((item) => item.id === id)?.name ?? '';
  }

  async function assign(groupName: string, id: string) {
    let saved = false;
    await executeMutation(
      albumCategoryMutation,
      [
        {
          method: 'PUT',
          groupName,
          categoryId: id || null,
          ...(needsName && groupName !== name.trim() && { displayName: name.trim() }),
        },
      ],
      {
        onSuccess: () => {
          saved = true;
        },
      },
    );
    return saved;
  }

  async function apply() {
    if (target.action === 'move') return assign(source, category);
    if (
      needsName &&
      next !== name.trim() &&
      (!folder || target.action === 'album') &&
      target.action !== 'create' &&
      !(await resolveAlbumFolder(next))
    )
      return false;
    if (target.action === 'create') {
      if (!(await resolveAlbumFolder(next))) return false;
      return assign(next, category);
    }
    const single = members[0];
    if (target.action === 'album' && 'preset' in single) {
      const folderId = await resolveAlbumFolder(next);
      if (
        folderId === undefined ||
        !(await executeMutation(moveSmartAlbumsMutation, [{ presets: [single.preset], folderId }]))
      )
        return false;
    } else {
      if (
        regular.length > 0 &&
        !(await handleUpdateAlbumsCustomGroup(
          regular.map(({ id }) => id),
          next || null,
        ))
      )
        return false;
      if (target.action !== 'album' && folder) {
        let saved = false;
        await executeMutation(
          searchFolderMutation,
          [next ? { method: 'PATCH', id: folder.id, name: next } : { method: 'DELETE', id: folder.id }],
          {
            onSuccess: () => {
              saved = true;
            },
          },
        );
        if (!saved) return false;
      }
    }
    // 只有新名称需要建立归属。移入已有分组或未分组时，绝不修改其他成员的大组。
    return !needsName || assign(next, category);
  }

  async function submit() {
    if (invalid) return;
    busy = true;
    try {
      if (!(await apply())) {
        failed = true;
        return;
      }
      onClose({ group: target.action === 'delete' ? null : next, category });
    } catch {
      failed = true;
    } finally {
      busy = false;
    }
  }
</script>

<Modal
  {title}
  size="small"
  onClose={() => {
    if (!busy) onClose();
  }}
>
  <ModalBody>
    <form
      class="flex flex-col gap-4 p-5"
      onsubmit={(event) => {
        event.preventDefault();
        void submit();
      }}
    >
      {#if target.action !== 'create'}<p class="font-medium wrap-anywhere">
          {target.action === 'album'
            ? members[0].albumName
            : sourceLabel + ' · ' + $t('albums_count', { values: { count: members.length } })}
        </p>{/if}
      {#if readOnly}
        <p role="alert">{$t('album_group_read_only')}</p>
      {:else if target.action === 'delete'}
        <p>{$t('album_group_remove_hint')}</p>
      {:else}
        {#if moving}
          <label class="flex flex-col gap-2"
            >{$t('album_target_category')}
            <select
              class="rounded-lg border bg-transparent p-2"
              disabled={busy}
              value={category}
              onchange={(e) => selectCategory(e.currentTarget.value)}
            >
              {#each categories as item (item.id)}
                <option value={item.id} disabled={target.action === 'move' && item.id === parent}>{item.name}</option>
              {/each}
            </select>
          </label>
        {/if}
        {#if target.action === 'album'}
          <label class="flex flex-col gap-2"
            >{$t('custom_group')}
            <select
              class="rounded-lg border bg-transparent p-2"
              disabled={busy}
              value={create ? -1 : choices.indexOf(name)}
              onchange={(event) => {
                const index = Number(event.currentTarget.value);
                create = index === -1;
                name = choices[index] ?? '';
              }}
            >
              {#each choices as choice, index (choice)}<option value={index}
                  >{groupLabel(directory, choice) || $t('ungrouped')}</option
                >{/each}
              <option value={-1}>{$t('album_group_new')}</option>
            </select>
          </label>
        {/if}
        {#if needsName}
          <Field label={$t('custom_group')}><Input bind:value={name} required maxlength={100} disabled={busy} /></Field>
        {/if}
      {/if}
      {#if duplicate}<p role="alert" class="text-sm text-danger">{$t('album_group_exists')}</p>{/if}
      {#if failed}<p role="alert">{$t('album_group_incomplete')}</p>{/if}
      <div class="flex justify-end gap-2">
        <Button variant="ghost" disabled={busy} onclick={() => onClose()}>{$t('cancel')}</Button>
        {#if !readOnly}<Button
            type="submit"
            color={target.action === 'delete' ? 'danger' : 'primary'}
            disabled={invalid}>{$t(target.action === 'delete' ? 'confirm' : 'save')}</Button
          >{/if}
      </div>
    </form>
  </ModalBody>
</Modal>
