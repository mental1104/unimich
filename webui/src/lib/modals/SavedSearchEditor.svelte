<script lang="ts">
  import DuplicateHints from '#lib/components/DuplicateHints.svelte';
  import CaptureTime from '#lib/components/shared-components/search-bar/CaptureTime.svelte';
  import GeoCircleEditor from '#lib/components/shared-components/search-bar/GeoCircleEditor.svelte';
  import PixelSizeEditor from '#lib/components/shared-components/search-bar/PixelSizeEditor.svelte';
  import { MediaType, QueryType } from '#lib/constants.ts';
  import { getAlbumCategoriesQuery } from '#lib/queries/album-category.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import {
    deleteSmartAlbum,
    resolveAlbumFolder,
    searchPresetMutation,
    type SearchPreset,
    type SearchPresetFolder,
  } from '#lib/queries/search-preset.query.ts';
  import type { SearchExifCondition } from '#lib/types.ts';
  import { groupPath } from '#lib/utils/album-directory.ts';
  import type { FileNameRule } from '#lib/utils/file-search-rules.ts';
  import { editableSizes } from '#lib/utils/pixel-sizes.ts';
  import {
    builtInSearchPresets,
    combineSearchConditions,
    getSearchConditionAtoms,
    type SearchConditionAtom,
    type SearchPresetConditions,
  } from '#lib/utils/search-presets.ts';
  import { createSearchRule, type SearchRuleField } from '#lib/utils/search-rule-editor.ts';
  import { captureBoundary, readDates, reversedDates, type Circle } from '#lib/utils/travel-filter.ts';
  import { Button, Field, Input, Modal, ModalBody, Switch, modalManager, toastManager } from '@immich/ui';
  import { mdiPencilOutline } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { DateTime } from 'luxon';
  import { tick } from 'svelte';
  import { t } from 'svelte-i18n';

  let circle = $state<Circle>();
  let clock = $state<string>();

  /** 模态编辑器持有独立草稿；取消、保存失败均不修改搜索栏。folderId空值表示未分组。 */
  type Props = {
    preset?: SearchPreset;
    initialName?: string;
    countsAsOrganized?: boolean;
    conditions?: SearchPresetConditions;
    folders: SearchPresetFolder[];
    folderId?: string | null;
    groupName?: string | null;
    groupNames?: string[];
    onRuleDraft?: (name: string, conditions: SearchPresetConditions) => void;
    onClose: (id?: string | null) => void;
  };
  const {
    preset,
    initialName = '',
    countsAsOrganized = true,
    conditions = {},
    folders,
    groupNames = [],
    groupName = null,
    folderId = null,
    onRuleDraft,
    onClose,
  }: Props = $props();
  const directory = createQuery(getAlbumCategoriesQuery, () => queryClient);
  let name = $state(preset?.name ?? initialName);
  const savedOrganized = preset?.countsAsOrganized !== false;
  let organized = $state(preset ? savedOrganized : countsAsOrganized);
  const otherGroups = $derived(groupNames.filter((name) => name && folders.every((f) => f.name.trim() !== name)));
  let folder = $state(
    preset?.folderId ??
      folderId ??
      (groupName ? (folders.find((f) => f.name.trim() === groupName)?.id ?? 'group:' + groupName) : ''),
  );

  const { anyOf = [], ...common } = preset?.conditions ?? conditions;
  let sections = $state([common, ...anyOf].map((rule) => getSearchConditionAtoms(editableSizes(rule), $t)));
  let active = $state(anyOf.length > 0 ? 1 : 0);
  const hintConditions = $derived.by(() => {
    const [base, ...groups] = sections.map((section) => combineSearchConditions(section));
    return groups.length > 0 ? { ...base, anyOf: groups } : base;
  });
  const atoms = $derived(sections[active]);
  const commonOnly = new Set(['query', 'queryAssetId', 'albumStatus', 'isArchive']);
  let field = $state<SearchRuleField | 'pixelSizes' | 'geo'>('mediaType');
  let sizes = $state<string[]>();
  let value = $state('image');
  let fileOperator = $state<FileNameRule['operator']>('startsWith');
  let recursive = $state(true);
  let operator = $state<SearchExifCondition['operator']>('eq');
  let editing = $state<SearchConditionAtom>();
  let form: HTMLFormElement;
  let busy = $state(false);
  let deleting = $state(false);
  let error = $state(false);
  const numeric = $derived(['iso', 'fNumber', 'exposureTime', 'focalLength'].includes(field));
  const boolean = $derived(field === 'isFavorite' || field === 'isArchive');
  const date = $derived(field === 'takenAfter' || field === 'takenBefore');
  const pending = $derived(
    !!editing ||
      (field === 'geo' && !!circle) ||
      ((date || field === 'directory' || field === 'versionCount') && !!value) ||
      (field === 'pixelSizes' && !!sizes?.length),
  );

  function selectGroup(index: number) {
    active = index;
    recursive = true;
    resetEditor();
  }

  function addGroup() {
    if (pending) {
      add();
      if (error) return;
    }
    if (sections.length === 1) {
      const first = atoms.filter((a) => !commonOnly.has(a.id));
      if (first.length > 0) sections = [atoms.filter((a) => commonOnly.has(a.id)), first];
    }
    sections.push([]);
    selectGroup(sections.length - 1);
  }

  function removeGroup() {
    sections.splice(active, 1);
    selectGroup(Math.min(active, sections.length - 1));
  }

  const replacing = $derived(
    !editing && (field === 'geo' || field === 'directory' || date) && atoms.some((atom) => atom.id === field),
  );
  const draft = $derived(combineSearchConditions(atoms));
  const categoryType = $derived(
    builtInSearchPresets.find((item) => item.conditions.mediaCategory === draft.mediaCategory)?.conditions.mediaType,
  );
  const categories = $derived(
    builtInSearchPresets.filter((item) => !draft.mediaType || item.conditions.mediaType === draft.mediaType),
  );
  const selectedCategory = $derived(categories.find((item) => item.conditions.mediaCategory === value));
  const fields = [
    ['mediaType', 'media'],
    ['geo', 'geo_circle'],
    ['pixelSizes', 'pixel_size'],
    ['mediaCategory', 'media_categories'],
    ['fileName', 'search_file_name'],
    ['directory', 'search_directory'],
    ['query', 'search'],
    ['isFavorite', 'favorites'],
    ['isArchive', 'archive'],
    ['versionCount', 'photo_versions_gt'],
    ['rating', 'rating'],
    ['country', 'country'],
    ['state', 'state'],
    ['city', 'city'],
    ['make', 'camera'],
    ['model', 'capture_device'],
    ['lensModel', 'camera_lens'],
    ['takenAfter', 'start_date'],
    ['takenBefore', 'end_date'],
    ['iso', 'iso'],
    ['fNumber', 'f_number'],
    ['exposureTime', 'exposure_time'],
    ['focalLength', 'focal_length'],
  ] as const;

  function editableField(atom: SearchConditionAtom) {
    const exif = atom.conditions.exifConditions?.[0];
    return exif?.field ?? fields.find(([id]) => id === atom.id && id !== 'isFavorite' && id !== 'isArchive')?.[0];
  }

  async function editCondition(atom: SearchConditionAtom, key: SearchRuleField | 'pixelSizes' | 'geo') {
    editing = atom;
    field = key;
    error = false;
    const c = atom.conditions;
    sizes = c.pixelSizes ? [...c.pixelSizes] : undefined;
    const exif = c.exifConditions?.[0];
    operator = exif?.operator ?? 'eq';
    fileOperator = c.fileName?.operator ?? 'startsWith';
    recursive = c.directory?.recursive ?? true;
    value =
      c.fileName?.values.join('\n') ??
      c.directory?.path ??
      c.query?.value ??
      String(exif?.value ?? c[atom.id as keyof SearchPresetConditions] ?? 'none');
    circle = c.geo;
    clock = undefined;
    if (key === 'takenAfter' || key === 'takenBefore') {
      const d = readDates(c.takenAfter, c.takenBefore);
      clock = d.afterTime ?? d.beforeTime;
      value = value.slice(0, 10);
    }
    await tick();
    const control =
      form.querySelector<HTMLElement>('input, textarea') ?? form.querySelector<HTMLSelectElement>('select:enabled');
    control?.focus();
  }

  function resetEditor() {
    editing = undefined;
    circle = undefined;
    clock = undefined;
    sizes = undefined;
    field = 'mediaType';
    value = MediaType.Image;
    error = false;
  }

  /** @returns 校验输入后按稳定原子ID替换同字段槽位；EXIF上下界保持独立。无效输入保留旧条件。 */
  function add() {
    try {
      if (field === 'pixelSizes' && (!sizes?.length || !form.reportValidity())) {
        error = true;
        return;
      }
      if (field === 'geo' && !circle) throw new Error('Invalid circle');
      const added = getSearchConditionAtoms(
        field === 'geo'
          ? { geo: circle }
          : field === 'pixelSizes'
            ? { pixelSizes: [...new Set(sizes)] }
            : createSearchRule(
                field,
                date && clock ? (captureBoundary(DateTime.fromISO(value), clock) ?? '') : value,
                operator,
                (editing?.conditions.query?.type as QueryType) ?? QueryType.SMART,
                {
                  operator: fileOperator,
                  recursive,
                },
              ),
        $t,
      );
      // 修改 EXIF 运算符时不能覆盖另一条已有边界。
      if (editing && atoms.some(({ id }) => id !== editing?.id && id === added[0].id)) {
        error = true;
        return;
      }
      sections[active] = [
        ...atoms.filter((atom) => atom.id !== editing?.id && added.every(({ id }) => id !== atom.id)),
        ...added,
      ];
      if (
        editing ||
        field === 'versionCount' ||
        field === 'directory' ||
        field === 'pixelSizes' ||
        field === 'geo' ||
        date
      )
        resetEditor();
      error = false;
    } catch {
      error = true;
    }
  }
  /** @returns 确认后删除自有规则；照片保持不变，失败保留弹框。 */
  async function remove() {
    if (!preset || busy) return;
    busy = true;
    try {
      const result = await deleteSmartAlbum(preset.id, async (name) =>
        Boolean(
          await modalManager.showDialog({
            title: $t('delete_album'),
            prompt: $t('saved_searches_rule_delete_shared', { values: { name } }),
            confirmText: $t('saved_searches_rule_delete_force'),
          }),
        ),
      );
      switch (result) {
        case 'deleted': {
          onClose(null);
          break;
        }
        case 'cancelled': {
          deleting = false;
          break;
        }
        case 'partial': {
          toastManager.danger($t('saved_searches_rule_delete_partial'));
          break;
        }
        case 'stale': {
          toastManager.danger($t('saved_searches_rule_delete_stale'));
          break;
        }
        // No default
      }
    } catch {
      toastManager.danger($t('errors.unable_to_delete_album'));
    } finally {
      busy = false;
    }
  }
  /** @returns 仅持久化当前草稿；日期倒置时拒绝保存，失败保留表单，成功关闭弹框。 */
  async function save() {
    if (pending) {
      add();
      if (editing || error) return;
    }
    const rules = sections.map((section) => combineSearchConditions(section));
    const invalid = rules.findIndex(
      (r, i) => (i > 0 && Object.keys(r).length === 0) || reversedDates(r.takenAfter, r.takenBefore),
    );
    const [conditions, ...alternatives] = rules;
    if (alternatives.length > 0) conditions.anyOf = alternatives;
    if (invalid !== -1) {
      selectGroup(invalid);
      error = true;
      return;
    }
    if (onRuleDraft) {
      onRuleDraft(name.trim(), conditions);
      onClose();
      return;
    }
    busy = true;
    try {
      const target = folder.startsWith('group:') ? await resolveAlbumFolder(folder.slice(6)) : folder;
      if (target === undefined) return;
      await executeMutation(
        searchPresetMutation,
        [
          {
            method: preset ? 'PATCH' : 'POST',
            id: preset?.id,
            name: name.trim(),
            conditions,
            countsAsOrganized: organized === savedOrganized ? undefined : organized,
            folderId: target || null,
          },
        ],
        { onSuccess: (saved) => onClose(saved?.id ?? preset?.id) },
      );
    } finally {
      busy = false;
    }
  }
</script>

<Modal
  title={onRuleDraft ? '富化规则条件' : $t(preset ? 'saved_searches_edit' : 'saved_searches_new')}
  size="large"
  onClose={() => {
    if (!busy) onClose();
  }}
>
  <ModalBody>
    {#if preset?.sharedAlbumId}<p class="px-5 py-2 text-sm">{$t('smart_share_hint')}</p>{/if}
    <!-- 原生select和input同时指定前景/背景，展开的option沿用相同配色。 -->
    <fieldset disabled={busy} class="flex flex-col gap-5 p-5">
      <div class="grid gap-4 sm:grid-cols-2">
        <Field label={$t('saved_searches_rule_name')}
          ><Input
            disabled={busy}
            bind:value={name}
            maxlength={100}
            placeholder={$t('saved_searches_rule_placeholder')}
          /></Field
        >
        {#if !onRuleDraft}
          <label class="flex flex-col gap-2 text-sm"
            >{$t('saved_searches_folder')}
            <select
              class="rounded-lg border bg-gray-100 p-3 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
              bind:value={folder}
              disabled={busy}
            >
              <option value="">{$t('saved_searches_ungrouped')}</option>
              {#each folders as item (item.id)}<option value={item.id}
                  >{groupPath(directory.data, item.name, $t('album_category_default'))}</option
                >{/each}
              {#each otherGroups as group (group)}<option value={'group:' + group}
                  >{groupPath(directory.data, group, $t('album_category_default'))}</option
                >{/each}
            </select>
          </label>{/if}
      </div>
      {#if !onRuleDraft}<DuplicateHints
          draft={{ kind: 'album', name, id: preset?.id, conditions: hintConditions }}
        />{/if}
      {#if !onRuleDraft}<Field
          label={$t('saved_searches_organized')}
          description={$t('saved_searches_organized_hint')}
          disabled={busy}
        >
          <Switch bind:checked={organized} />
        </Field>{/if}
      <section class="rounded-xl border p-4" aria-label={$t('saved_searches_match_all')}>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="text-sm font-semibold">{$t(sections.length > 1 ? 'rule_groups' : 'saved_searches_match_all')}</p>
          <Button
            size="small"
            variant="outline"
            disabled={sections.length >= 65 || !!editing || (active > 0 && atoms.length === 0 && !pending)}
            onclick={addGroup}>{$t('rule_group_add')}</Button
          >
        </div>
        <p class="my-2 text-sm text-gray-600 dark:text-gray-300">
          {$t(sections.length > 1 ? 'rule_group_hint' : 'rule_group_start')}
        </p>
        {#if sections.length > 1}
          <div class="mb-3 grid max-h-44 grid-cols-1 gap-1 overflow-y-auto">
            {#each sections as part, i (i)}
              <button
                type="button"
                class="flex min-w-0 items-center gap-3 rounded-lg border px-3 py-2 text-start text-sm hover:bg-primary/5 aria-pressed:border-primary aria-pressed:bg-primary/10"
                disabled={pending}
                aria-pressed={active === i}
                onclick={() => selectGroup(i)}
                aria-label={i ? $t('rule_group') + ' ' + i : $t('rule_common')}
              >
                <span class="shrink-0 font-medium">{i ? $t('rule_group') + ' ' + i : $t('rule_common')}</span>
                <span
                  class="truncate text-sm text-gray-600 dark:text-gray-300"
                  title={part.map((a) => a.label).join(' · ')}
                  >{part.map((a) => a.label).join(' · ') || (i ? $t('saved_searches_rule_required') : $t('none'))}</span
                >
              </button>
            {/each}
          </div>
          <div class="flex items-center justify-between">
            <span class="text-sm font-semibold">{active ? $t('rule_group') + ' ' + active : $t('rule_common')}</span>
            {#if active}<Button size="small" variant="ghost" color="danger" disabled={!!editing} onclick={removeGroup}
                >{$t('rule_group_remove')}</Button
              >{/if}
          </div>
        {/if}
        {#if atoms.length === 0 && (active > 0 || sections.length === 1)}<p class="py-4 text-sm text-gray-500">
            {$t('saved_searches_rule_required')}
          </p>{/if}
        {#each atoms as atom (atom.id)}
          {const key = $derived(editableField(atom))}
          <div class="flex items-center justify-between gap-2 border-b py-2 last:border-b-0">
            <span class="grow text-sm wrap-anywhere">{atom.label}</span>
            {#if key}
              <Button
                size="small"
                variant="ghost"
                leadingIcon={mdiPencilOutline}
                aria-label={`${$t('edit')}: ${atom.label}`}
                disabled={!!editing}
                onclick={() => editCondition(atom, key)}
              />
            {/if}
            <Button
              size="small"
              variant="ghost"
              disabled={editing?.id === atom.id}
              aria-label={`${$t('saved_searches_remove_condition')}: ${atom.label}`}
              onclick={() => (sections[active] = atoms.filter(({ id }) => id !== atom.id))}>×</Button
            >
          </div>
        {/each}
      </section>
      <form
        bind:this={form}
        class="flex flex-col gap-3 rounded-xl bg-primary/5 p-4"
        onsubmit={(event) => {
          event.preventDefault();
          add();
        }}
      >
        <label class="text-sm font-medium" for="search-rule-field">{$t('filter_by')}</label>
        <div class="flex flex-wrap items-end gap-2">
          <select
            id="search-rule-field"
            disabled={!!editing}
            class="min-w-32 rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
            bind:value={field}
            onchange={() => {
              circle = undefined;
              clock = undefined;
              sizes = field === 'pixelSizes' && draft.pixelSizes ? [...draft.pixelSizes] : undefined;
              switch (field) {
                case 'mediaCategory': {
                  value = draft.mediaCategory ?? '';
                  break;
                }
                case 'mediaType': {
                  value = categoryType ?? MediaType.Image;
                  break;
                }
                case 'versionCount': {
                  value = String(draft.versionCount ?? 3);
                  break;
                }
                default: {
                  value = field === 'rating' ? '5' : '';
                }
              }
              error = false;
            }}
          >
            {#each fields.filter(([id]) => (!active || !commonOnly.has(id)) && (!onRuleDraft || (id !== 'query' && id !== 'isArchive'))) as [id, label] (id)}<option
                value={id}>{$t(label)}</option
              >{/each}
          </select>
          {#if numeric}
            <select
              class="rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
              bind:value={operator}
              aria-label={$t('saved_searches_operator')}
            >
              <option value="eq">=</option><option value="gte">≥</option><option value="lte">≤</option><option
                value="gt">&gt;</option
              ><option value="lt">&lt;</option>
            </select>
          {/if}
          {#if field === 'fileName'}
            <select
              class="rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
              bind:value={fileOperator}
              aria-label={$t('search_file_operator')}
            >
              <option value="startsWith">{$t('search_file_starts')}</option><option value="endsWith"
                >{$t('search_file_ends')}</option
              ><option value="contains">{$t('search_file_contains')}</option>
            </select>
            <textarea
              class="w-full rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
              rows="3"
              bind:value
              aria-label={$t('saved_searches_condition_value')}
              placeholder={$t('search_file_example')}></textarea>
          {:else if field === 'mediaType'}
            <select
              class="rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
              bind:value
              aria-label={$t('saved_searches_condition_value')}
            >
              <option value={MediaType.Image} disabled={categoryType === MediaType.Video}>{$t('photos')}</option><option
                value={MediaType.Video}
                disabled={categoryType === MediaType.Image}>{$t('videos')}</option
              >
            </select>
          {:else if field === 'geo'}<GeoCircleEditor bind:circle />
          {:else if field === 'pixelSizes'}
            <PixelSizeEditor bind:sizes />
          {:else if field === 'mediaCategory'}
            <select
              class="max-w-full min-w-0 rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
              bind:value
              aria-label={$t('saved_searches_condition_value')}
            >
              <option value="" disabled>{$t('select')}</option>
              {#each categories as category (category.id)}
                <option value={category.conditions.mediaCategory}>{$t(category.title)}</option>
              {/each}
            </select>
          {:else if field === 'versionCount'}
            <input
              type="number"
              min="0"
              max="2147483647"
              step="1"
              required
              class="w-28 rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
              {value}
              oninput={(e) => (value = e.currentTarget.value)}
              aria-label={$t('photo_versions_gt')}
            />
          {:else if field === 'rating'}
            <select
              class="rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
              bind:value
              aria-label={$t('saved_searches_condition_value')}
            >
              {#each [5, 4, 3, 2, 1, 0] as rating (rating)}<option value={String(rating)}>{rating} ★</option>{/each}
              <option value="none">{$t('none')}</option>
            </select>
          {:else if !boolean}
            <input
              class="min-w-0 flex-1 rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
              type={date ? 'date' : 'text'}
              inputmode={numeric ? 'decimal' : 'text'}
              bind:value
              aria-label={$t('saved_searches_condition_value')}
              placeholder={field === 'exposureTime' ? '0.008 s (1/125)' : ''}
            />
          {/if}
          {#if date}<CaptureTime
              bind:clock
              label={$t(field === 'takenAfter' ? 'start_date' : 'end_date')}
              disabled={!value}
            />{/if}
          {#if field === 'directory'}<label class="flex items-center gap-2 text-sm"
              ><input type="checkbox" bind:checked={recursive} />{$t('search_directory_recursive')}</label
            >{/if}
          <Button
            type="submit"
            variant="outline"
            disabled={busy ||
              (field === 'geo' && !circle) ||
              (field === 'pixelSizes' && !sizes?.length) ||
              (field === 'mediaCategory' && !selectedCategory)}
            >{$t(editing ? 'done' : 'saved_searches_add_condition')}</Button
          >
          {#if editing}<Button type="button" variant="ghost" onclick={resetEditor}>{$t('cancel')}</Button>{/if}
        </div>
        {#if field === 'mediaCategory' && selectedCategory}
          <p class="text-xs text-gray-600 dark:text-gray-300">{$t(selectedCategory.description)}</p>
        {/if}
        {#if field === 'fileName'}<p class="text-xs text-gray-500">
            {$t('search_file_hint')}
            {$t('search_file_literal')}
          </p>{/if}
        {#if replacing}<p class="text-xs font-medium text-primary">{$t('rule_group_replace')}</p>{/if}
        {#if field === 'directory'}<p class="text-xs text-gray-500">{$t('search_directory_boundary')}</p>{/if}
      </form>
      {#if error}<p role="alert" class="text-sm text-red-500">{$t('saved_searches_invalid')}</p>{/if}
      {#if deleting}<div role="alert" class="flex flex-wrap items-center gap-2 text-sm">
          <p class="grow">{$t('saved_searches_rule_delete')}</p>
          <Button color="danger" size="small" onclick={remove}>{$t('confirm')}</Button><Button
            variant="ghost"
            size="small"
            onclick={() => (deleting = false)}>{$t('cancel')}</Button
          >
        </div>{/if}
      <div class="flex justify-end gap-2">
        {#if preset}<Button variant="ghost" color="danger" disabled={busy} onclick={() => (deleting = true)}
            >{$t('delete')}</Button
          >
          <div class="grow"></div>{/if}
        <Button variant="ghost" disabled={busy} onclick={() => onClose()}>{$t('cancel')}</Button>
        <Button disabled={busy || !name.trim() || (sections.every((s) => s.length === 0) && !pending)} onclick={save}
          >{onRuleDraft ? '使用条件' : $t('save')}</Button
        >
      </div>
    </fieldset>
  </ModalBody>
</Modal>
