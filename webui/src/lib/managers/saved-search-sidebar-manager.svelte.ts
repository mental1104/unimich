import { SvelteSet } from 'svelte/reactivity';

/** 只维护左侧规则树展开状态；不持有条件或照片，不负责持久化。 */
class SavedSearchSidebarManager {
  expanded = $state(false);
  folders = new SvelteSet<string>();
}
export const savedSearchSidebarManager = new SavedSearchSidebarManager();
