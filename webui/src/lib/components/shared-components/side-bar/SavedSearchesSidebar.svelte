<script lang="ts">
  import SidebarGroupHeader from '#lib/components/shared-components/side-bar/SidebarGroupHeader.svelte';
  import { savedSearchSidebarManager as tree } from '#lib/managers/saved-search-sidebar-manager.svelte.ts';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import SavedSearchFolderEditor from '#lib/modals/SavedSearchFolderEditor.svelte';
  import { getAllAlbumsQuery } from '#lib/queries/album.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import {
    getSearchCatalogQuery,
    searchFolderMoveMutation,
    searchPresetMoveMutation,
    type SearchPreset,
  } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { Button, Icon, modalManager } from '@immich/ui';
  import {
    mdiChevronDown,
    mdiChevronRight,
    mdiFolderMultipleOutline,
    mdiFolderOutline,
    mdiFolderPlusOutline,
    mdiPencilOutline,
    mdiPlus,
  } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';

  const isSavedSearch = $derived(page.url.pathname.startsWith(Route.savedSearches()));
  const catalog = createQuery(
    () => ({ ...getSearchCatalogQuery(), enabled: tree.expanded || isSavedSearch }),
    () => queryClient,
  );
  const folders = $derived(catalog.data?.folders ?? []);
  const regular = createQuery(
    () => ({ ...getAllAlbumsQuery(), enabled: tree.expanded }),
    () => queryClient,
  );
  const groups = $derived.by(() => {
    const result = folders.map((f) => ({ ...f, regularOnly: false }));
    for (const album of regular.data ?? []) {
      const name = album.customGroupName?.trim();
      if (name && result.every((f) => f.name.trim() !== name))
        result.push({ name, id: 'group:' + name, regularOnly: true });
    }
    return result;
  });
  const groupNames = $derived(groups.map((f) => f.name));
  const presets = $derived(catalog.data?.presets ?? []);
  const selectedFolderId = $derived(
    page.url.pathname === Route.albums()
      ? ((page.shallow?.url ?? page.url).searchParams.get('folderId') ??
          ((page.shallow?.url ?? page.url).searchParams.has('group')
            ? 'group:' + (page.shallow?.url ?? page.url).searchParams.get('group')
            : null))
      : null,
  );
  const selectedId = $derived(isSavedSearch ? (page.shallow?.url ?? page.url).searchParams.get('ruleId') : null);

  $effect(() => {
    if (!isSavedSearch && !selectedFolderId) return;
    tree.expanded = true;
    const folderId = presets.find(({ id }) => id === selectedId)?.folderId;
    if (folderId) tree.folders.add(folderId);
  });

  const folderDragType = 'application/x-immich-search-folder';
  let draggingFolderId = $state<string | null>(null);
  let folderDropTarget = $state<{ id: string; beforeId: string | null; after: boolean } | null>(null);
  const dragType = 'application/x-immich-search-rule';
  let draggingId = $state<string | null>(null);
  let moving = $state(false);
  /** 当前落点；空锚点代表组末尾，after只用于显示插入线。 */
  let dropTarget = $state<{ folderId: string | null; beforeId: string | null; id: string; after: boolean } | null>(
    null,
  );
  /** @param event 拖拽事件。@param rule 被拖规则。@returns 设置内部拖拽数据，保留冒泡使上传层识别内部拖动。 */
  function startDrag(event: DragEvent, rule: SearchPreset) {
    if (!event.dataTransfer || moving) {
      event.preventDefault();
      return;
    }
    endDrag();
    draggingId = rule.id;
    event.dataTransfer.effectAllowed = 'move';
    event.dataTransfer.setData(dragType, rule.id);
  }
  /** @returns 清理拖动及插入线，不导航或修改规则。 */
  function endDrag() {
    draggingId = null;
    dropTarget = null;
    draggingFolderId = null;
    folderDropTarget = null;
  }
  /** @param event 拖拽事件。@returns 只接收当前规则树的拖动，文件及外部链接仍走原逻辑。 */
  function acceptDrag(event: DragEvent): boolean {
    if (!draggingId || moving || !event.dataTransfer?.types.includes(dragType)) return false;
    event.preventDefault();
    event.stopPropagation();
    event.dataTransfer.dropEffect = 'move';
    return true;
  }
  /** @param event 当前鼠标落点。@param rule 命中规则。@returns 按上下半行确定插入位置，仅显示预览线。 */
  function hoverRule(event: DragEvent, rule: SearchPreset) {
    if (!acceptDrag(event)) return;
    if (rule.id === draggingId) {
      dropTarget = null;
      return;
    }
    const bounds = (event.currentTarget as HTMLElement).getBoundingClientRect();
    const after = event.clientY > bounds.top + bounds.height / 2;
    const folderId = rule.folderId ?? null;
    const siblings = presets.filter((item) => (item.folderId ?? null) === folderId && item.id !== draggingId);
    const index = siblings.findIndex((item) => item.id === rule.id);
    dropTarget = { folderId, beforeId: after ? (siblings[index + 1]?.id ?? null) : rule.id, id: rule.id, after };
  }
  /** @param event 拖拽事件。@param folderId 目标文件夹，空表示未分组。@returns 设置组末落点，支持空文件夹和关闭的文件夹。 */
  function hoverFolder(event: DragEvent, folderId: string | null) {
    if (draggingFolderId && folderId && acceptFolderDrag(event)) {
      if (folderId === draggingFolderId) {
        folderDropTarget = null;
        return;
      }
      const bounds = (event.currentTarget as HTMLElement).getBoundingClientRect();
      const after = event.clientY > bounds.top + bounds.height / 2;
      const siblings = folders.filter((folder) => folder.id !== draggingFolderId);
      const index = siblings.findIndex((folder) => folder.id === folderId);
      folderDropTarget = { id: folderId, beforeId: after ? (siblings[index + 1]?.id ?? null) : folderId, after };
      return;
    }
    if (!acceptDrag(event)) return;
    dropTarget = { folderId, beforeId: null, id: folderId ?? 'ungrouped', after: false };
  }
  /** @param event 最终释放事件。@returns 仅提交规则位置，失败保留服务器原顺序，避免覆盖并发编辑的条件。 */
  async function dropRule(event: DragEvent) {
    if (draggingFolderId && acceptFolderDrag(event)) {
      if (!folderDropTarget) {
        endDrag();
        return;
      }
      const command = { id: draggingFolderId, beforeId: folderDropTarget.beforeId };
      endDrag();
      moving = true;
      try {
        await executeMutation(searchFolderMoveMutation, [command]);
      } finally {
        moving = false;
      }
      return;
    }
    if (!acceptDrag(event) || !dropTarget || !draggingId) return;
    const command = { id: draggingId, folderId: dropTarget.folderId, beforeId: dropTarget.beforeId };
    endDrag();
    moving = true;
    try {
      await executeMutation(searchPresetMoveMutation, [command]);
    } finally {
      moving = false;
    }
  }

  /** 目录与规则使用独立拖拽类型，不能把规则移动误判为分组排序。 */
  function startFolderDrag(event: DragEvent, id: string) {
    if (!event.dataTransfer || moving) {
      event.preventDefault();
      return;
    }
    endDrag();
    draggingFolderId = id;
    event.dataTransfer.effectAllowed = 'move';
    event.dataTransfer.setData(folderDragType, id);
  }
  function acceptFolderDrag(event: DragEvent) {
    if (!draggingFolderId || moving || !event.dataTransfer?.types.includes(folderDragType)) return false;
    event.preventDefault();
    event.stopPropagation();
    event.dataTransfer.dropEffect = 'move';
    return true;
  }
  /** @param folderId 新建规则的默认一级文件夹，可省略。@returns 保存成功后直接打开其照片；取消不改变页面。 */
  async function create(folderId?: string) {
    const id = await modalManager.show(SavedSearchEditor, { folders, folderId, groupNames });
    if (id) await goto(Route.savedSearches({ ruleId: id }));
  }

  async function editRule(event: MouseEvent, preset: SearchPreset) {
    event.preventDefault();
    event.stopPropagation();
    if (moving) return;
    const id = await modalManager.show(SavedSearchEditor, { preset, folders, groupNames });
    if (id === null && selectedId === preset.id) await goto(Route.albums());
  }
</script>

{#snippet ruleLink(preset: SearchPreset)}
  <a
    class="block truncate rounded-e-full px-3 py-2 hover:bg-subtle"
    class:font-semibold={selectedId === preset.id}
    class:text-primary={selectedId === preset.id}
    class:opacity-40={draggingId === preset.id}
    class:border-t-2={dropTarget?.id === preset.id && !dropTarget.after}
    class:border-b-2={dropTarget?.id === preset.id && dropTarget.after}
    class:border-primary={dropTarget?.id === preset.id}
    aria-current={selectedId === preset.id ? 'page' : undefined}
    draggable={!moving}
    title={$t('saved_searches_drag_rule')}
    oncontextmenu={(event) => editRule(event, preset)}
    ondragstart={(event) => startDrag(event, preset)}
    ondragend={endDrag}
    ondragover={(event) => hoverRule(event, preset)}
    ondrop={dropRule}
    href={Route.savedSearches({ ruleId: preset.id })}>{preset.name}</a
  >
{/snippet}

<SidebarGroupHeader
  title={$t('album_all_groups')}
  href={Route.albums()}
  icon={mdiFolderMultipleOutline}
  active={false}
  toggleLabel={$t('album_groups_toggle')}
  controls="saved-search-rule-tree"
  bind:expanded={tree.expanded}
/>
{#if tree.expanded}
  <div aria-busy={moving} id="saved-search-rule-tree" class="ps-7 pb-2 text-sm" aria-label={$t('album_all_groups')}>
    {#if catalog.isPending || regular.isPending}<p role="status" class="px-3 py-2 opacity-60">{$t('loading')}</p>
    {:else if catalog.isError}<Button size="small" variant="ghost" onclick={() => catalog.refetch()}
        >{$t('retry')}</Button
      >
    {:else}
      {#each presets.filter((preset) => !preset.folderId) as preset (preset.id)}
        {@render ruleLink(preset)}
      {/each}
      {#each groups as folder (folder.id)}
        <div class="group">
          <div class="flex items-center">
            <button
              type="button"
              class="shrink-0 rounded-full p-2 hover:bg-subtle"
              aria-label={`${$t('saved_searches_toggle_folder')}: ${folder.name}`}
              aria-expanded={tree.folders.has(folder.id)}
              aria-controls={`saved-search-folder-${folder.id}`}
              ondragover={(event) => !folder.regularOnly && hoverFolder(event, folder.id)}
              ondrop={dropRule}
              onclick={() => {
                if (tree.folders.has(folder.id)) tree.folders.delete(folder.id);
                else tree.folders.add(folder.id);
              }}
            >
              <Icon icon={tree.folders.has(folder.id) ? mdiChevronDown : mdiChevronRight} size="14" class="shrink-0" />
            </button>
            <a
              href={Route.albumGroups(folder.regularOnly ? { group: folder.name } : { folderId: folder.id })}
              class="flex min-w-0 grow items-center gap-2 rounded-lg py-2 pr-1 text-sm font-medium hover:bg-subtle"
              class:text-primary={selectedFolderId === folder.id}
              class:bg-subtle={selectedFolderId === folder.id}
              class:opacity-40={draggingFolderId === folder.id}
              class:border-t-2={folderDropTarget?.id === folder.id && !folderDropTarget.after}
              class:border-b-2={folderDropTarget?.id === folder.id && folderDropTarget.after}
              class:border-primary={folderDropTarget?.id === folder.id}
              class:ring-2={dropTarget?.id === folder.id}
              class:ring-primary={dropTarget?.id === folder.id}
              aria-current={selectedFolderId === folder.id ? 'page' : undefined}
              draggable={!moving && !folder.regularOnly}
              title={folder.regularOnly ? folder.name : folder.name + ' · ' + $t('saved_searches_drag_folder')}
              oncontextmenu={(event) => {
                event.preventDefault();
                event.stopPropagation();
                if (!folder.regularOnly && !moving) void modalManager.show(SavedSearchFolderEditor, { folder });
              }}
              ondragstart={(event) => !folder.regularOnly && startFolderDrag(event, folder.id)}
              ondragend={endDrag}
              ondragover={(event) => !folder.regularOnly && hoverFolder(event, folder.id)}
              ondrop={dropRule}
            >
              <Icon icon={mdiFolderOutline} size="18" class="shrink-0" /><span class="min-w-0 truncate"
                >{folder.name}</span
              >
            </a>
            {#if !folder.regularOnly}<button
                type="button"
                class="shrink-0 rounded-sm p-1 opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 max-md:opacity-100"
                aria-label={`${$t('saved_searches_rename_folder')}: ${folder.name}`}
                onclick={() => modalManager.show(SavedSearchFolderEditor, { folder })}
                ><Icon icon={mdiPencilOutline} size="14" /></button
              >{/if}
          </div>
          {#if tree.folders.has(folder.id)}
            <div id={`saved-search-folder-${folder.id}`} class="ps-6">
              {#each (regular.data ?? []).filter((a) => a.customGroupName?.trim() === folder.name.trim()) as album (album.id)}
                <a class="block truncate rounded-e-full px-3 py-2 hover:bg-subtle" href={Route.viewAlbum(album)}
                  >{album.albumName || $t('unnamed_album')}</a
                >
              {/each}
              {#each presets.filter((preset) => preset.folderId === folder.id) as preset (preset.id)}
                {@render ruleLink(preset)}
              {/each}
            </div>
          {/if}
        </div>
      {/each}
      {#if draggingId}
        <button
          type="button"
          class="mb-1 w-full rounded-lg border border-dashed px-3 py-2 text-left"
          class:ring-2={dropTarget?.id === 'ungrouped'}
          class:ring-primary={dropTarget?.id === 'ungrouped'}
          ondragover={(event) => hoverFolder(event, null)}
          ondrop={dropRule}>{$t('saved_searches_ungrouped')}</button
        >
      {/if}
      <div class="mt-1 flex flex-wrap items-center gap-1">
        <Button
          size="small"
          variant="ghost"
          aria-label={$t('saved_searches_new')}
          leadingIcon={mdiPlus}
          onclick={() => create()}>{$t('create')}</Button
        >
        <Button
          size="small"
          variant="ghost"
          aria-label={$t('saved_searches_new_folder')}
          onclick={() => modalManager.show(SavedSearchFolderEditor, {})}
          ><Icon icon={mdiFolderPlusOutline} size="18" /></Button
        >
      </div>
    {/if}
  </div>
{/if}
