<script lang="ts">
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import type { FileNameRule } from '#lib/utils/file-search-rules.ts';
  import { t } from 'svelte-i18n';

  let rule = $derived(searchManager.filter.fileName);
  let text = $state(rule?.values.join('\n') ?? '');
  let operator = $state<FileNameRule['operator']>(rule?.operator ?? 'startsWith');
  let accepted = $state(JSON.stringify(rule));
  let error = $state('');
  let input = $state<HTMLTextAreaElement>();
  $effect(() => {
    const snapshot = JSON.stringify(rule);
    if (snapshot !== accepted) {
      accepted = snapshot;
      text = rule?.values.join('\n') ?? '';
      operator = rule?.operator ?? operator;
      error = '';
      input?.setCustomValidity('');
    }
  });
  function update() {
    const values = [
      ...new Set(
        text
          .split(/\r?\n/)
          .map((value) => value.trim())
          .filter(Boolean),
      ),
    ];
    error =
      values.length > 20 || values.some((value) => value.length > 256 || value.includes('\0'))
        ? $t('search_file_invalid')
        : '';
    input?.setCustomValidity(error);
    if (error) return;
    const next = values.length > 0 ? { operator, values } : undefined;
    accepted = JSON.stringify(next);
    searchManager.filter.fileName = next;
  }
</script>

<div class="space-y-3">
  <p class="text-sm text-immich-fg/60 dark:text-immich-dark-fg/60">{$t('search_file_hint')}</p>
  <label class="block text-sm"
    ><span class="mb-1 block">{$t('search_file_operator')}</span>
    <select
      class="min-h-10 w-full rounded-lg border border-light-300 bg-transparent px-3 dark:border-dark-500"
      value={operator}
      onchange={(event) => {
        operator = event.currentTarget.value as FileNameRule['operator'];
        update();
      }}
    >
      <option value="startsWith">{$t('search_file_starts')}</option><option value="endsWith"
        >{$t('search_file_ends')}</option
      ><option value="contains">{$t('search_file_contains')}</option>
    </select>
  </label>
  <label class="block text-sm"
    ><span class="mb-1 block">{$t('search_file_values')}</span>
    <textarea
      bind:this={input}
      rows="3"
      value={text}
      aria-invalid={Boolean(error)}
      class="w-full resize-y rounded-lg border border-light-300 bg-transparent p-3 font-mono text-sm dark:border-dark-500"
      placeholder={$t('search_file_example')}
      oninput={(event) => {
        text = event.currentTarget.value;
        update();
      }}
      onkeydown={(event) => {
        if (event.key === 'Enter') event.stopPropagation();
      }}></textarea>
  </label>
  {#if error}<p role="alert" class="text-sm text-red-600">{error}</p>{/if}
  <p class="text-xs text-immich-fg/50 dark:text-immich-dark-fg/50">{$t('search_file_literal')}</p>
</div>
