<script lang="ts">
  import BottomInfo from '#lib/components/shared-components/side-bar/BottomInfo.svelte';
  import SavedSearchesSidebar from '#lib/components/shared-components/side-bar/SavedSearchesSidebar.svelte';
  import SidebarGroupHeader from '#lib/components/shared-components/side-bar/SidebarGroupHeader.svelte';
  import Sidebar from '#lib/components/sidebar/Sidebar.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
  import { Route } from '#lib/route.ts';
  import { recentAlbumsDropdown } from '#lib/stores/preferences.store.ts';
  import { isQueueRoute } from '#lib/utils/navigation.ts';
  import { NavbarItem } from '@immich/ui';
  import {
    mdiAccount,
    mdiAccountOutline,
    mdiCameraIris,
    mdiCards,
    mdiCardsOutline,
    mdiCompass,
    mdiCompassOutline,
    mdiImageAlbum,
    mdiImageMultiple,
    mdiImageMultipleOutline,
    mdiInboxArrowDownOutline,
    mdiLink,
    mdiMap,
    mdiMapOutline,
    mdiTagMultipleOutline,
    mdiTrashCan,
    mdiTrashCanOutline,
    mdiTrayFull,
  } from '@mdi/js';
  import type { Snippet } from 'svelte';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';

  let { tagTree }: { tagTree?: Snippet } = $props();
  let tagsExpanded = $state(false);
  const query = createPreloadedQuery(getUserConfigQuery);
  const config = $derived(query.data);

  $effect(() => {
    if (page.url.pathname.startsWith(Route.savedSearches())) $recentAlbumsDropdown = true;
  });
</script>

<Sidebar ariaLabel={$t('primary')}>
  <NavbarItem title={$t('photos')} href={Route.photos()} icon={mdiImageMultipleOutline} activeIcon={mdiImageMultiple} />

  <NavbarItem
    title={$t('explore')}
    href={Route.explore()}
    icon={mdiCompassOutline}
    activeIcon={mdiCompass}
    active={page.url.pathname.startsWith(Route.explore())}
  />
  <NavbarItem
    title={$t('studio.title')}
    href={Route.studio()}
    icon={mdiCameraIris}
    active={page.url.pathname === Route.studio() || page.url.pathname.startsWith(Route.photography())}
  />

  <SidebarGroupHeader
    title={$t('albums')}
    href={Route.albums()}
    icon={mdiImageAlbum}
    flipped
    active={page.url.pathname === Route.albums() || page.url.pathname.startsWith(Route.savedSearches())}
    toggleLabel={$t('albums_toggle')}
    controls="sidebar-albums"
    bind:expanded={$recentAlbumsDropdown}
  />
  {#if $recentAlbumsDropdown}
    <div id="sidebar-albums">
      <div class="ps-4"><SavedSearchesSidebar /></div>
    </div>
  {/if}

  {#if config.map.enabled}
    <NavbarItem title={$t('map')} href={Route.map()} icon={mdiMapOutline} activeIcon={mdiMap} />
  {/if}

  {#if authManager.preferences.memories.enabled && authManager.preferences.memories.sidebarWeb}
    <NavbarItem title={$t('memories')} href={Route.memories()} icon={mdiCardsOutline} activeIcon={mdiCards} />
  {/if}

  {#if authManager.preferences.people.enabled && authManager.preferences.people.sidebarWeb}
    <NavbarItem title={$t('people')} href={Route.people()} icon={mdiAccountOutline} activeIcon={mdiAccount} />
  {/if}

  {#if authManager.preferences.sharedLinks.enabled && authManager.preferences.sharedLinks.sidebarWeb}
    <NavbarItem title={$t('shared_links')} href={Route.sharedLinks()} icon={mdiLink} />
  {/if}

  {#if tagTree}
    <SidebarGroupHeader
      title={$t('tags')}
      href={Route.tags()}
      icon={mdiTagMultipleOutline}
      flipped
      active
      toggleLabel={[$t(tagsExpanded ? 'collapse' : 'expand'), $t('tags')].join(' ')}
      controls="sidebar-tags"
      bind:expanded={tagsExpanded}
    />
    {#if tagsExpanded}
      <div id="sidebar-tags">{@render tagTree()}</div>
    {/if}
  {:else if authManager.preferences.tags.enabled && authManager.preferences.tags.sidebarWeb}
    <NavbarItem title={$t('tags')} href={Route.tags()} icon={{ icon: mdiTagMultipleOutline, flipped: true }} />
  {/if}

  {#if authManager.user.isAdmin}
    <NavbarItem
      title={$t('admin.queues')}
      href={Route.queues()}
      icon={mdiTrayFull}
      active={isQueueRoute(page.route.id)}
    />
  {/if}

  <NavbarItem title={$t('pending_albums')} href={Route.pendingAlbums()} icon={mdiInboxArrowDownOutline} />

  {#if config.trash.enabled}
    <NavbarItem title={$t('trash')} href={Route.trash()} icon={mdiTrashCanOutline} activeIcon={mdiTrashCan} />
  {/if}

  <BottomInfo />
</Sidebar>
