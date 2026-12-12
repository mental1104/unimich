import { SvelteSet } from 'svelte/reactivity';

/** 相册页与侧栏共享本次浏览的检索词和展开状态。 */
class SavedSearchSidebarManager {
  expanded = $state(false);
  search = $state('');
  collapsedCategories = new SvelteSet<string>();
  folders = new SvelteSet<string>();
}
export const savedSearchSidebarManager = new SavedSearchSidebarManager();
