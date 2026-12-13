<script lang="ts">
  import { maxPixelSizes, screenshotPreset, tallPortrait } from '#lib/utils/pixel-sizes.ts';
  import { t } from 'svelte-i18n';

  let { sizes = $bindable() }: { sizes?: string[] } = $props();
  const rows = $derived((sizes ?? []).filter((size) => size !== tallPortrait));
  const tall = $derived(sizes?.includes(tallPortrait) ?? false);

  const visibleRows = $derived(rows.length > 0 || tall ? rows : ['x']);
  function update(next: string[], includeTall = tall) {
    const values = includeTall ? [...next, tallPortrait] : next;
    sizes = values.length > 0 ? values : undefined;
  }
  function change(index: number, width: string, height: string, rotate: boolean) {
    const next = [...rows];
    next[index] = width + 'x' + height + (rotate ? ':rotate' : '');
    update(next);
  }
</script>

<div class="flex w-full flex-col gap-3 text-sm">
  <p class="text-xs text-gray-600 dark:text-gray-300">{$t('pixel_size_hint')}</p>
  {#if !sizes?.length}
    <div class="flex flex-wrap gap-2">
      <button
        class="rounded-lg border px-3 py-1.5"
        type="button"
        onclick={() => (sizes = screenshotPreset('iphone-screenshot'))}>{$t('iphone_screenshots')}</button
      >
      <button
        class="rounded-lg border px-3 py-1.5"
        type="button"
        onclick={() => (sizes = screenshotPreset('ipad-screenshot'))}>{$t('ipad_screenshots')}</button
      >
    </div>
  {/if}
  <div class="max-h-60 space-y-2 overflow-y-auto p-1">
    {#each visibleRows as row, index (index)}
      {const pair = $derived(row.split(':', 1)[0].split('x'))}
      {const rotate = $derived(row.endsWith(':rotate'))}
      <div class="flex flex-wrap items-center gap-2">
        <label class="flex items-center gap-1"
          >{$t('width')}
          <input
            class="w-20 rounded-lg border bg-gray-100 p-2 dark:bg-gray-800"
            inputmode="numeric"
            pattern="[1-9][0-9]*"
            maxlength="6"
            required={!!sizes?.length}
            placeholder="1179"
            value={pair[0]}
            oninput={(event) => change(index, event.currentTarget.value, pair[1], rotate)}
          />
        </label>
        ×
        <label class="flex items-center gap-1"
          >{$t('height')}
          <input
            class="w-20 rounded-lg border bg-gray-100 p-2 dark:bg-gray-800"
            inputmode="numeric"
            pattern="[1-9][0-9]*"
            maxlength="6"
            required={!!sizes?.length}
            placeholder="2556"
            value={pair[1]}
            oninput={(event) => change(index, pair[0], event.currentTarget.value, rotate)}
          />
        </label>
        px
        <label class="flex items-center gap-1"
          ><input type="checkbox" checked={rotate} onchange={() => change(index, pair[0], pair[1], !rotate)} />{$t(
            'pixel_rotate',
          )}</label
        >
        {#if rows.length}
          <button
            type="button"
            class="px-2 text-lg"
            aria-label={$t('remove') + ' ' + (index + 1)}
            onclick={() => update(rows.filter((_, i) => i !== index))}>×</button
          >
        {/if}
      </div>
    {/each}
  </div>
  <div class="flex flex-wrap items-center gap-3">
    <button
      type="button"
      class="dark:text-dark-primary text-primary disabled:opacity-50"
      disabled={!sizes?.length || sizes.length >= maxPixelSizes || rows.some((row) => !/^[1-9]\d*x[1-9]\d*/.test(row))}
      onclick={() => update([...rows, 'x'])}>+ {$t('pixel_size')}</button
    >
    <label class="flex items-center gap-1"
      ><input
        type="checkbox"
        disabled={!tall && rows.length >= maxPixelSizes}
        checked={tall}
        onchange={() => update(rows, !tall)}
      />{$t('pixel_tall')}</label
    >
  </div>
</div>
