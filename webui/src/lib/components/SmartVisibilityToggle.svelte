<script lang="ts">
  import type { SearchPreset } from '#lib/queries/search-preset.query.ts';
  import { setSmartHidden, smartVisibility } from '#lib/queries/smart-visibility.query.ts';

  let { preset }: { preset: SearchPreset } = $props();
  const visibility = smartVisibility();
  const hidden = $derived(visibility.data?.[preset.id] === 'true');
  let saving = $state(false),
    error = $state(false);
  async function toggle() {
    saving = true;
    error = false;
    try {
      await setSmartHidden([preset.id], !hidden);
    } catch {
      error = true;
    } finally {
      saving = false;
    }
  }
</script>

{#if visibility.isError}
  <button type="button" onclick={() => visibility.refetch()}>重试读取展示设置</button>
{:else if !hidden && preset.countsAsOrganized === false}
  <span class="text-sm opacity-70">未参与整理，无法隐藏</span>
{:else}
  <button
    type="button"
    role="switch"
    aria-checked={hidden}
    disabled={saving || visibility.isPending}
    onclick={toggle}
    title="只影响我的相簿列表和侧栏，可在标签管理的「重复与冗余」中恢复"
    class="flex items-center gap-2 rounded-lg px-2 py-1.5 text-sm hover:bg-current/5 disabled:opacity-50"
  >
    <span class="w-8 rounded-full p-0.5 {hidden ? 'bg-primary' : 'bg-gray-400'}"
      ><span class="block size-3 rounded-full bg-white transition-transform {hidden ? 'translate-x-4' : ''}"
      ></span></span
    >
    {preset.countsAsOrganized === false ? '隐藏展示（未参与整理）' : '隐藏展示，继续参与整理'}</button
  >
  {#if error}<span role="alert" class="text-sm text-red-500">保存失败，请重试</span>{/if}
{/if}
