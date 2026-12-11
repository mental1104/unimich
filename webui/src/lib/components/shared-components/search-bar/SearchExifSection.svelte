<script lang="ts">
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import { Button } from '@immich/ui';
  import { t } from 'svelte-i18n';

  let exifField = $state<'iso' | 'fNumber' | 'exposureTime' | 'focalLength'>('iso');
  let exifOperator = $state<'gt' | 'gte' | 'lt' | 'lte' | 'eq'>('gt');
  let exifValue = $state('');
  let invalid = $state(false);
  let fieldSelect = $state<HTMLSelectElement>();

  const fields = [
    { value: 'iso', label: 'ISO' },
    { value: 'fNumber', label: '光圈（f/）' },
    { value: 'exposureTime', label: '快门速度' },
    { value: 'focalLength', label: '焦段（mm）' },
  ] as const;
  const operators = [
    { value: 'gt', label: '大于 (>)' },
    { value: 'gte', label: '大于等于 (≥)' },
    { value: 'lt', label: '小于 (<)' },
    { value: 'lte', label: '小于等于 (≤)' },
    { value: 'eq', label: '等于 (=)' },
  ] as const;

  const parseValue = () => {
    const rawValue = exifValue.trim();
    if (!rawValue) return undefined;
    const rawParts = rawValue.split('/');
    if (rawParts.length > 2 || rawParts.some((part) => !part.trim())) return undefined;
    const parts = rawParts.map((part) => Number(part.trim()));
    const value = parts.length === 2 ? parts[0] / parts[1] : parts[0];
    return Number.isFinite(value) && value > 0 && !(parts.length === 2 && parts[1] === 0) ? value : undefined;
  };

  export function hasPendingCondition() {
    return parseValue() !== undefined;
  }

  export function hasDraft() {
    return exifValue.trim().length > 0;
  }

  export function clearPendingCondition() {
    exifValue = '';
    invalid = false;
  }

  export function addCondition() {
    const value = parseValue();
    invalid = value === undefined;
    if (invalid) {
      fieldSelect?.focus();
      return false;
    }
    searchManager.addExifCondition({ field: exifField, operator: exifOperator, value: value! });
    exifValue = '';
    fieldSelect?.focus();
    return true;
  }
</script>

<section aria-label="曝光与镜头条件">
  <p class="pb-4 text-sm text-immich-fg/65 dark:text-immich-dark-fg/65">{$t('search_panel_exif_draft')}</p>

  <div class="grid grid-cols-2 gap-3 sm:grid-cols-[1fr_1fr_1.2fr_auto] sm:items-end">
    <label class="col-span-2 flex flex-col gap-1.5 text-sm sm:col-span-1">
      <span>参数</span>
      <select
        bind:this={fieldSelect}
        class="min-w-0 rounded-lg border border-immich-fg/20 bg-white px-3 py-2 dark:bg-immich-dark-bg"
        bind:value={exifField}
      >
        {#each fields as field (field.value)}
          <option value={field.value}>{field.label}</option>
        {/each}
      </select>
    </label>
    <label class="flex flex-col gap-1.5 text-sm">
      <span>比较方式</span>
      <select
        class="min-w-0 rounded-lg border border-immich-fg/20 bg-white px-3 py-2 dark:bg-immich-dark-bg"
        bind:value={exifOperator}
      >
        {#each operators as operator (operator.value)}
          <option value={operator.value}>{operator.label}</option>
        {/each}
      </select>
    </label>
    <label class="flex flex-col gap-1.5 text-sm">
      <span>{exifField === 'exposureTime' ? '快门速度' : '数值'}</span>
      <input
        class="min-w-0 rounded-lg border border-immich-fg/20 bg-white px-3 py-2 dark:bg-immich-dark-bg"
        type="text"
        inputmode="decimal"
        placeholder={exifField === 'exposureTime'
          ? '例如 1/30'
          : exifField === 'focalLength'
            ? '例如 85'
            : exifField === 'fNumber'
              ? '例如 2.8'
              : '例如 400'}
        bind:value={exifValue}
        aria-invalid={invalid}
        oninput={() => (invalid = false)}
        onkeydown={(event) => event.key === 'Enter' && event.preventDefault()}
      />
    </label>
  </div>
  {#if invalid}<p role="alert" class="mt-2 text-sm text-red-600">{$t('search_panel_exif_invalid')}</p>{/if}
  <div class="mt-3 flex justify-end">
    <Button size="small" variant="outline" disabled={!hasDraft()} onclick={addCondition}
      >{$t('search_panel_add_exif')}</Button
    >
  </div>
</section>
