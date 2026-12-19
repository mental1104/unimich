<script lang="ts">
  import DuplicateHints from '#lib/components/DuplicateHints.svelte';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import { queryClient } from '#lib/queries/client.ts';
  import {
    changeRule,
    getRulesQuery,
    ruleMatches,
    submitRule,
    type Draft,
    type Preview,
    type Rule,
  } from '#lib/queries/tag-rules.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
  import { AssetMediaSize, type TagResponseDto } from '@immich/sdk';
  import { modalManager } from '@immich/ui';
  import { createQuery } from '@tanstack/svelte-query';
  import TagOrigin from './TagOrigin.svelte';

  let { tags }: { tags: TagResponseDto[] } = $props();
  const rules = createQuery(getRulesQuery, () => queryClient);
  let draft = $state<Pick<Draft, 'conditions' | 'name'>>();
  let target = $state('');
  let history = $state(false);
  let autoTag = $state(false);
  let exclusive = $state(false);
  let search = $state('');
  let filter = $state('');
  const visible = $derived(
    (rules.data ?? []).filter((r) => {
      const path = tags.find((t) => t.id === r.tagId)?.value ?? '';
      if (filter === 'review' && (!r.autoTag || r.matches <= r.tagged)) return false;
      if (filter === 'paused' && r.enabled && r.failures < 3) return false;
      if (filter === 'auto' && !r.autoTag) return false;
      return (r.name + ' ' + path + ' ' + JSON.stringify(r.conditions))
        .toLowerCase()
        .includes(search.trim().toLowerCase());
    }),
  );
  let preview = $state<Preview>();
  let busy = $state(false);
  let error = $state('');
  let opened = $state('');
  let matches = $state<string[]>([]);
  let more = $state(false);
  const tag = $derived(tags.find((t) => t.value === target));
  function edit(rule?: Rule) {
    void modalManager.show(SavedSearchEditor, {
      folders: [],
      initialName: rule ? rule.name + ' 副本' : draft?.name,
      conditions: rule?.conditions ?? draft?.conditions,
      onRuleDraft: (name: string, conditions: SearchPresetConditions) => {
        if (rule) {
          target = tags.find((t) => t.id === rule.tagId)?.value ?? '';
          history = false;
          autoTag = rule.autoTag ?? false;
          exclusive = rule.exclusive ?? false;
        }
        draft = { name, conditions };
        preview = undefined;
        error = '';
      },
    });
  }
  async function perform(action: () => Promise<void>) {
    if (busy) return;
    busy = true;
    error = '';
    try {
      await action();
    } catch (error_) {
      error = error_ instanceof Error ? error_.message : '操作失败';
      preview = undefined;
    } finally {
      busy = false;
    }
  }
  function submit(save: boolean) {
    return perform(async () => {
      if (!draft || !tag || (save && !preview)) return;
      const result = await submitRule(
        { ...draft, tagId: tag.id, history, autoTag, exclusive: autoTag && exclusive },
        save ? preview?.revision : undefined,
      );
      if (!save) {
        preview = result;
        return;
      }
      draft = undefined;
      target = '';
      autoTag = exclusive = false;
      history = false;
      preview = undefined;
      await rules.refetch();
    });
  }
  function change(rule: Rule, action: Parameters<typeof changeRule>[1]) {
    if (action === 'delete' && !confirm('删除规则「' + rule.name + '」和它的派生匹配记录？正式标签会保留。')) return;
    return perform(async () => {
      await changeRule(rule.id, action);
      opened = '';
      matches = [];
      await rules.refetch();
    });
  }
  function show(id: string, append = false) {
    return perform(async () => {
      if (!append && opened === id) {
        opened = '';
        matches = [];
        return;
      }
      const page = await ruleMatches(id, append ? matches.at(-1) : '', filter === 'review');
      opened = id;
      more = page.length === 60;
      matches = append ? [...matches, ...page] : page;
    });
  }
</script>

{#snippet grid(ids: string[])}
  <div class="grid grid-cols-4 gap-1 sm:grid-cols-6 lg:grid-cols-12">
    {#each ids as id (id)}
      <a href={Route.viewAsset({ id })} target="_blank" rel="noopener"
        ><img
          class="aspect-square w-full rounded-lg object-cover"
          loading="lazy"
          src={getAssetMediaUrl({ id, size: AssetMediaSize.Thumbnail })}
          alt="查看匹配素材"
        /></a
      >
    {/each}
  </div>
{/snippet}

<fieldset disabled={busy} class="my-5 flex min-w-0 flex-col gap-4">
  <div class="flex flex-col gap-4 rounded-2xl border border-current/10 p-5">
    <h2 class="text-lg font-semibold">设置自动打标</h2>
    <p class="opacity-75">
      元数据就绪后由 DAG
      匹配照片和视频。观察模式只记录命中。自动打标仅写入注册后新入库的素材，暂停和删除都保留已写入的标签。
    </p>
    <div class="flex flex-wrap items-center gap-3">
      <button type="button" onclick={() => edit()}>{draft ? '修改条件' : '设置匹配条件'}</button>
      {#if draft}<strong>{draft.name}</strong>{/if}
      <label class="flex min-w-0 flex-1 items-center gap-2"
        >目标标签
        <input
          class="min-w-28 flex-1 rounded-lg border border-current/20 bg-transparent p-2"
          list="rule-targets"
          placeholder="搜索已有标签"
          bind:value={target}
          oninput={() => (preview = undefined)}
        /></label
      >
      <datalist id="rule-targets"
        >{#each tags as t (t.id)}<option value={t.value}></option>{/each}</datalist
      >
    </div>
    {#if draft}<DuplicateHints
        {tags}
        rules={rules.data}
        draft={{ kind: 'rule', name: draft.name, conditions: draft.conditions, tagId: tag?.id }}
      />{/if}
    {#if target && !tag}<p>请选择列表中的完整标签路径。</p>{/if}
    <label class="flex items-center gap-2"
      ><input
        type="checkbox"
        bind:checked={autoTag}
        onchange={() => {
          history = false;
          preview = undefined;
        }}
      />自动打标 · 仅新增</label
    >
    {#if autoTag}<label class="flex items-center gap-2"
        ><input type="checkbox" bind:checked={exclusive} onchange={() => (preview = undefined)} />作品互斥 ·
        同时命中多个作品时留待复核</label
      >{:else}<label class="flex items-center gap-2"
        ><input
          type="checkbox"
          bind:checked={history}
          onchange={() => (preview = undefined)}
        />包含历史素材（默认仅处理注册后入库的素材）</label
      >{/if}
    {#if preview}
      <div class="rounded-xl bg-current/5 p-3" aria-live="polite">
        <p class="mb-2">
          当前匹配 <strong>{preview.count}</strong> 项，其中 {preview.existing} 项已有此正式标签。{history
            ? '注册后会核对历史素材。'
            : '仅供预览，现有素材不会回填。'}
        </p>
        {#if preview.existing > 0 && preview.count > 0}<p class="mb-2 text-primary">
            目标标签覆盖了本次命中的 {((preview.existing / preview.count) * 100).toLocaleString(undefined, {
              maximumFractionDigits: 2,
            })}%，还有 {preview.count - preview.existing} 项未带此标签。
          </p>{/if}
        {@render grid(preview.samples)}
      </div>
    {/if}
    <div class="flex flex-wrap gap-2">
      <button type="button" disabled={!draft || !tag} onclick={() => submit(false)}>预览匹配</button>
      <button type="button" class="bg-primary text-white" disabled={!preview || !tag} onclick={() => submit(true)}
        >注册并启用</button
      >
    </div>
  </div>
  {#if error}<p role="alert" class="text-red-500">{error}</p>{/if}
  <h2 class="font-semibold">我的规则 · {visible.length} / {rules.data?.length ?? 0}</h2>
  <div class="flex flex-wrap gap-3">
    <input
      type="search"
      aria-label="搜索规则"
      placeholder="搜索标签、规则、文件名前缀或目录"
      class="min-w-48 flex-1 rounded-xl border border-current/20 bg-transparent px-3 py-2"
      bind:value={search}
    />
    <select
      aria-label="规则状态"
      class="rounded-xl border border-current/20 bg-transparent p-2"
      bind:value={filter}
      onchange={() => {
        opened = '';
        matches = [];
      }}
    >
      <option value="">全部规则</option><option value="auto">自动打标</option><option value="review">待复核</option
      ><option value="paused">暂停或失败</option>
    </select>
  </div>
  {#if filter === 'review'}<p>
      命中但没有正式标签的素材包括作品冲突和已手动移除的标签。点击缩略图可在详情中确认标签。
    </p>{/if}
  {#if rules.isError}<p role="alert">无法读取规则，请稍后刷新。</p>
  {:else if rules.isPending}正在加载…
  {:else}
    {#each visible as rule (rule.id)}
      <section class="flex flex-col gap-3 rounded-xl border border-current/10 p-4">
        <div class="flex flex-wrap items-center gap-2">
          {#if rule.dagNode === 'enrichment' && rule.matches > 0}<TagOrigin />{/if}<strong>{rule.name}</strong> → {tags.find(
            (t) => t.id === rule.tagId,
          )?.value ?? '标签已移除'}
        </div>
        <p class="opacity-75">
          {rule.autoTag ? '自动打标' : '观察'}{rule.exclusive ? ' · 作品互斥' : ''} · {rule.enabled
            ? rule.failures >= 3
              ? '执行失败，等待重试'
              : rule.failures
                ? '等待重试'
                : rule.checked
                  ? '已启用'
                  : '等待首次执行'
            : '已暂停'} · {rule.history ? '包含历史' : '仅新增'}{rule.checked
            ? ' · 上次检查 ' + new Date(rule.checked).toLocaleString()
            : ''}
        </p>
        {#if rule.autoTag}<p>
            已带标签 {rule.tagged} · 待复核 {rule.matches - rule.tagged} · 从 {new Date(rule.created).toLocaleString()} 起入库
          </p>{/if}
        <details>
          <summary class="cursor-pointer">查看匹配条件</summary>
          <pre class="mt-2 whitespace-pre-wrap break-all rounded-lg bg-current/5 p-3 text-xs">{JSON.stringify(
              rule.conditions,
              null,
              2,
            )}</pre>
        </details>
        <div class="flex flex-wrap gap-2">
          <button type="button" onclick={() => show(rule.id)}
            >{opened === rule.id ? '收起' : filter === 'review' ? '查看待复核' : '查看匹配'} · {filter === 'review'
              ? rule.matches - rule.tagged
              : rule.matches}</button
          >
          <button type="button" onclick={() => edit(rule)}>查看条件并复制</button>
          <button type="button" onclick={() => change(rule, rule.enabled ? 'pause' : 'resume')}
            >{rule.enabled ? '暂停' : '恢复'}</button
          >
          {#if rule.enabled}<button type="button" onclick={() => change(rule, 'retry')}>重新匹配</button>{/if}
          <button type="button" class="text-red-500" onclick={() => change(rule, 'delete')}>删除</button>
        </div>
        {#if opened === rule.id}
          {#if matches.length}{@render grid(matches)}{:else}暂无匹配素材{/if}
          {#if more}<button type="button" onclick={() => show(rule.id, true)}>加载更多</button>{/if}
        {/if}
      </section>
    {:else}<p class="opacity-70">没有符合条件的规则。</p>{/each}
  {/if}
</fieldset>

<style>
  button {
    border: 1px solid color-mix(in srgb, currentColor 20%, transparent);
    border-radius: 0.6rem;
    padding: 0.5rem 0.85rem;
  }
  button:disabled {
    opacity: 0.45;
  }
  button:enabled:hover {
    box-shadow: 0 0 0 1px currentColor;
  }
</style>
