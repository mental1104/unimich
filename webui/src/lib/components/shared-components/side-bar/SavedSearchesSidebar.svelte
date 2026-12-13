<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { savedSearchSidebarManager as tree } from '#lib/managers/saved-search-sidebar-manager.svelte.ts';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import SavedSearchFolderEditor from '#lib/modals/SavedSearchFolderEditor.svelte';
  import { getAlbumCategoriesQuery } from '#lib/queries/album-category.query.ts';
  import { getAllAlbumsQuery } from '#lib/queries/album.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import {
    getSearchCatalogQuery,
    searchFolderMoveMutation,
    searchPresetMoveMutation,
    type SearchPreset,
  } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { manageAlbumGroup, moveAlbumAction, showGroupMenu } from '#lib/services/album-group.service.ts';
  import { isAlbumEditor, isAlbumOwner } from '#lib/services/album.service.ts';
  import {
    AlbumFilter,
    AlbumSortBy,
    albumViewSettings,
    customAlbumOrders,
    locale,
  } from '#lib/stores/preferences.store.ts';
  import {
    albumMatcher,
    categoryFor,
    directoryGroups,
    groupLabel,
    mixedEntries,
    sharedDirectory,
    smartEntries,
  } from '#lib/utils/album-directory.ts';
  import { albumScope, withAlbumScope } from '#lib/utils/album-navigation.ts';
  import { sortAlbums } from '#lib/utils/album-utils.ts';
  import { Button, Icon, menuManager, modalManager } from '@immich/ui';
  import {
    mdiChevronDown,
    mdiChevronRight,
    mdiFolderMultipleOutline,
    mdiFolderOutline,
    mdiFolderPlusOutline,
    mdiImageAlbum,
    mdiImageSearchOutline,
    mdiMagnify,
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

  const directory = createQuery(
    () => ({ ...getAlbumCategoriesQuery(), enabled: tree.expanded }),
    () => queryClient,
  );
  const presets = $derived(catalog.data?.presets ?? []);
  const smart = $derived(smartEntries(catalog.data));
  const groupNames = $derived([
    ...new Set([
      ...folders.map((f) => f.name.trim()),
      ...(regular.data ?? []).map((a) => a.customGroupName?.trim() || ''),
    ]),
  ]);
  const searching = $derived(tree.search.trim().length > 0);
  const groups = $derived.by(() => {
    const settings = $albumViewSettings;
    const match = albumMatcher(tree.search, directory.data, $t('ungrouped'), $t('album_category_default'));
    const mirrors = new Set(presets.map((p) => p.sharedAlbumId));
    const { regular: albums, smart: rules } =
      settings.filter === AlbumFilter.Shared
        ? sharedDirectory(regular.data ?? [], smart)
        : {
            regular: (regular.data ?? []).filter(
              (a) => !mirrors.has(a.id) && (settings.filter !== AlbumFilter.Owned || isAlbumOwner(a)),
            ),
            smart,
          };
    const custom = settings.sortBy === AlbumSortBy.Custom;
    const ordered = custom ? albums : sortAlbums(albums, { sortBy: settings.sortBy, orderBy: settings.sortOrder });
    const saved = custom
      ? [
          ...new Set([
            ...($customAlbumOrders[authManager.user.id] ?? []),
            ...albums.map((a) => a.id),
            ...rules.map((a) => a.id),
          ]),
        ]
      : undefined;
    const entries = mixedEntries(
      ordered.filter((album) => match(album)),
      rules.filter((album) => match(album)),
      settings,
      $locale,
      saved,
    );
    return directoryGroups(entries, folders, $locale, !searching && settings.filter !== AlbumFilter.Shared);
  });
  const categories = $derived(
    [{ id: '', name: $t('album_category_default') }, ...(directory.data?.categories ?? [])]
      .map((category) => ({
        ...category,
        groups: groups.filter((folder) => categoryFor(directory.data, folder.name) === category.id),
      }))
      .filter((category) => !searching || category.groups.length),
  );
  const current = $derived(page.shallow?.url ?? page.url);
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
    const active = presets.find(({ id }) => id === selectedId);
    if (active) tree.folders.add(active.folderId ?? 'ungrouped');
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
      if (!command.folderId) tree.folders.add('ungrouped');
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
    if (page.url.pathname === Route.albums()) {
      void menuManager.show({
        target: event.currentTarget as HTMLElement,
        items: [
          {
            title: $t('saved_searches_edit'),
            icon: mdiPencilOutline,
            onAction: () => modalManager.show(SavedSearchEditor, { preset, folders, groupNames }),
          },
          moveAlbumAction($t, preset.id),
        ],
      });
      return;
    }
    const id = await modalManager.show(SavedSearchEditor, { preset, folders, groupNames });
    if (id === null && selectedId === preset.id) await goto(Route.albums());
  }
</script>

{#snippet ruleLink(preset: SearchPreset, scope: URL)}
  <a
    class="flex items-start gap-2 rounded-lg border-y-2 border-transparent px-2 py-1 text-sm hover:bg-subtle"
    class:font-semibold={selectedId === preset.id}
    class:text-primary={selectedId === preset.id}
    class:opacity-40={draggingId === preset.id}
    class:border-t-primary={dropTarget?.id === preset.id && !dropTarget.after}
    class:border-b-primary={dropTarget?.id === preset.id && dropTarget.after}
    aria-current={selectedId === preset.id ? 'page' : undefined}
    draggable={!moving}
    title={$t('saved_searches_drag_rule')}
    oncontextmenu={(event) => editRule(event, preset)}
    ondragstart={(event) => startDrag(event, preset)}
    ondragend={endDrag}
    ondragover={(event) => hoverRule(event, preset)}
    ondrop={dropRule}
    href={withAlbumScope(Route.savedSearches({ ruleId: preset.id }), scope)}
    ><Icon icon={mdiImageSearchOutline} size="16" class="mt-0.5 shrink-0 text-primary" /><span
      class="min-w-0 wrap-anywhere">{preset.name}</span
    ></a
  >
{/snippet}

<button
  type="button"
  aria-label={$t('album_groups_toggle')}
  aria-expanded={tree.expanded}
  aria-controls={tree.expanded ? 'saved-search-rule-tree' : undefined}
  class="flex w-full items-center rounded-e-full hover:bg-subtle hover:text-primary"
  onclick={() => (tree.expanded = !tree.expanded)}
>
  <span class="flex min-w-0 grow items-center gap-4 py-3 ps-5">
    <Icon icon={mdiFolderMultipleOutline} size="1.375em" class="shrink-0" />
    <span class="truncate text-sm font-medium">{$t('album_categories')}</span>
  </span>
  <span class="shrink-0 p-3"><Icon icon={tree.expanded ? mdiChevronDown : mdiChevronRight} size="18" /></span>
</button>
{#if tree.expanded}
  <div
    aria-busy={moving}
    id="saved-search-rule-tree"
    data-testid="album-directory"
    class="px-2 pb-2 text-sm"
    aria-label={$t('album_all_groups')}
  >
    <label
      class="mx-1 mb-2 flex items-center gap-2 rounded-lg bg-subtle px-2 py-1.5 focus-within:ring-1 focus-within:ring-primary"
    >
      <Icon icon={mdiMagnify} size="17" class="shrink-0" />
      <input
        type="search"
        class="min-w-0 grow bg-transparent text-sm outline-none"
        placeholder={$t('search_albums')}
        aria-label={$t('search_albums')}
        bind:value={tree.search}
      />
    </label>
    {#if catalog.isPending || regular.isPending || directory.isPending}
      <p role="status" class="px-3 py-2 opacity-60">{$t('loading')}</p>
    {:else}
      {#if catalog.isError || regular.isError || directory.isError}
        <Button
          size="small"
          variant="ghost"
          onclick={() => {
            if (catalog.isError) void catalog.refetch();
            if (regular.isError) void regular.refetch();
            if (directory.isError) void directory.refetch();
          }}>{$t('retry')}</Button
        >
      {/if}
      {#each categories as category (category.id)}
        {const expanded = $derived(searching || !tree.collapsedCategories.has(category.id))}
        <div data-album-category={category.id} class="mt-1 flex min-w-0 items-center">
          <button
            type="button"
            class="shrink-0 rounded-sm p-1 hover:bg-subtle"
            aria-expanded={expanded}
            aria-label={category.name}
            disabled={searching}
            onclick={() => {
              if (expanded) tree.collapsedCategories.add(category.id);
              else tree.collapsedCategories.delete(category.id);
            }}
          >
            <Icon icon={expanded ? mdiChevronDown : mdiChevronRight} size="16" /></button
          >
          <a
            class="min-w-0 grow rounded-lg px-1 py-1.5 text-sm font-semibold wrap-anywhere hover:bg-subtle"
            href={Route.albumCategory(category.id)}
            class:text-primary={current.pathname === Route.albums() &&
              (current.searchParams.get('category') ?? 'default') === (category.id || 'default') &&
              !selectedFolderId}>{category.name}</a
          >
        </div>
        {#if expanded}
          {#each category.groups as folder (folder.id)}
            {const label = $derived(groupLabel(directory.data, folder.name) || $t('ungrouped'))}
            {const opened = $derived(searching || tree.folders.has(folder.id))}
            {const scope = $derived(
              new URL(
                albumScope(category.id || null, folder.name, folder.regularOnly ? undefined : folder.id),
                page.url.href,
              ),
            )}
            <div class="group ps-2">
              <div data-album-group={folder.name} class="flex items-center">
                <button
                  type="button"
                  class="shrink-0 rounded-full p-1 hover:bg-subtle"
                  aria-label={`${$t('saved_searches_toggle_folder')}: ${label}`}
                  aria-expanded={opened}
                  disabled={searching}
                  aria-controls={`saved-search-folder-${folder.id}`}
                  ondragover={(event) => !folder.regularOnly && hoverFolder(event, folder.id)}
                  ondrop={dropRule}
                  onclick={() => {
                    if (tree.folders.has(folder.id)) tree.folders.delete(folder.id);
                    else tree.folders.add(folder.id);
                  }}
                >
                  <Icon icon={opened ? mdiChevronDown : mdiChevronRight} size="14" class="shrink-0" />
                </button>
                <a
                  href={scope.pathname + scope.search.replaceAll('+', '%20')}
                  class="flex min-w-0 grow items-center gap-1.5 rounded-lg border-y-2 border-transparent py-1 pr-1 text-sm font-medium hover:bg-subtle"
                  class:text-primary={selectedFolderId === folder.id}
                  class:bg-subtle={selectedFolderId === folder.id}
                  class:opacity-40={draggingFolderId === folder.id}
                  class:border-t-primary={folderDropTarget?.id === folder.id && !folderDropTarget.after}
                  class:border-b-primary={folderDropTarget?.id === folder.id && folderDropTarget.after}
                  class:ring-2={dropTarget?.id === folder.id}
                  class:ring-primary={dropTarget?.id === folder.id}
                  aria-current={selectedFolderId === folder.id ? 'page' : undefined}
                  draggable={!moving && !folder.regularOnly}
                  title={folder.regularOnly ? label : label + ' · ' + $t('saved_searches_drag_folder')}
                  oncontextmenu={(event) => {
                    event.preventDefault();
                    event.stopPropagation();
                    if (moving) return;
                    if (page.url.pathname === Route.albums() && folder.count > 0) {
                      const active = selectedFolderId === folder.id;
                      showGroupMenu(event, $t, folder.name, ({ group, category }) => {
                        if (!active) return;
                        const destination = albumScope(
                          category,
                          group,
                          group && !folder.regularOnly ? folder.id : undefined,
                        );
                        void goto(destination, { replace: true, shallow: true });
                      });
                    } else if (!folder.regularOnly) {
                      if (label === folder.name) {
                        void modalManager.show(SavedSearchFolderEditor, { folder });
                      } else {
                        showGroupMenu(event, $t, folder.name, () => {});
                      }
                    }
                  }}
                  ondragstart={(event) => !folder.regularOnly && startFolderDrag(event, folder.id)}
                  ondragend={endDrag}
                  ondragover={(event) => !folder.regularOnly && hoverFolder(event, folder.id)}
                  ondrop={dropRule}
                >
                  <Icon icon={mdiFolderOutline} size="18" class="shrink-0" /><span class="min-w-0 wrap-anywhere"
                    >{label}</span
                  >
                </a>
                {#if !folder.regularOnly}<button
                    type="button"
                    class="shrink-0 rounded-sm p-1 opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 max-md:opacity-100"
                    aria-label={`${$t('saved_searches_rename_folder')}: ${label}`}
                    onclick={() =>
                      label === folder.name
                        ? modalManager.show(SavedSearchFolderEditor, { folder })
                        : manageAlbumGroup($t, { action: 'rename', name: folder.name })}
                    ><Icon icon={mdiPencilOutline} size="14" /></button
                  >{/if}
              </div>

              {#if opened}
                <div id={`saved-search-folder-${folder.id}`} class="ms-3 border-s ps-1">
                  {#each folder.entries as album (album.id)}
                    {#if 'preset' in album}
                      {@render ruleLink(album.preset, scope)}
                    {:else}
                      <a
                        class="flex items-start gap-2 rounded-lg px-2 py-1.5 text-sm hover:bg-subtle"
                        class:text-primary={page.url.pathname === Route.viewAlbum(album)}
                        aria-current={page.url.pathname === Route.viewAlbum(album) ? 'page' : undefined}
                        oncontextmenu={(event) => {
                          if (page.url.pathname !== Route.albums() || !isAlbumEditor(album)) return;
                          event.preventDefault();
                          void menuManager.show({ target: event.currentTarget, items: [moveAlbumAction($t, album)] });
                        }}
                        href={withAlbumScope(Route.viewAlbum(album), scope)}
                      >
                        <Icon icon={mdiImageAlbum} size="16" class="mt-0.5 shrink-0" /><span
                          class="min-w-0 wrap-anywhere">{album.albumName || $t('unnamed_album')}</span
                        ></a
                      >
                    {/if}
                  {/each}
                </div>
              {/if}
            </div>
          {/each}
        {/if}
      {:else}
        <p role="status" class="px-2 py-1.5 text-immich-fg/70 dark:text-immich-dark-fg/70">{$t('no_albums_found')}</p>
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
