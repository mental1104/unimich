<script lang="ts">
  import { offlinePlaces } from '#lib/managers/offline-places.svelte.ts';
  import type { PersonalPlace, Position } from '#lib/utils/offline-places.ts';
  import { FormModal } from '@immich/ui';
  import { mdiBookmarkOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';

  let { owner, point, saved, onClose }: { owner: string; point: Position; saved?: PersonalPlace; onClose: () => void } =
    $props();
  let name = $state(saved?.name ?? '');
  let radius = $state(saved?.radius ?? 100);
  let remove = $state(false);
  let error = $state(false);
  const center = $derived(saved ?? point);
  function submit() {
    try {
      offlinePlaces.save(
        owner,
        saved,
        remove ? undefined : { name: name.trim(), radius, latitude: center.latitude, longitude: center.longitude },
      );
      onClose();
    } catch {
      error = true;
    }
  }
</script>

<FormModal
  size="small"
  title={saved ? $t('geo_personal_edit') : $t('geo_personal_add')}
  icon={mdiBookmarkOutline}
  {onClose}
  onSubmit={submit}
  submitColor={remove ? 'danger' : 'primary'}
  submitText={remove ? $t('geo_personal_delete') : $t('save')}
  disabled={!remove && (!name.trim() || !Number.isSafeInteger(radius) || radius < 10 || radius > 5000)}
>
  <div class="flex flex-col gap-4 text-sm" data-testid="personal-place-form">
    <p class="text-xs tabular-nums opacity-70">{center.latitude.toFixed(5)}, {center.longitude.toFixed(5)}</p>
    <label class="flex flex-col gap-2"
      >{$t('geo_personal_name')}
      <input
        type="text"
        class="rounded-lg border bg-transparent px-3 py-2"
        bind:value={name}
        disabled={remove}
        maxlength="64"
        placeholder={$t('geo_personal_example')}
        required
      />
    </label>
    <label class="flex flex-col gap-2"
      >{$t('geo_personal_radius')}
      <input
        type="number"
        class="rounded-lg border bg-transparent px-3 py-2"
        min="10"
        max="5000"
        step="1"
        bind:value={radius}
        disabled={remove}
        required
      />
    </label>
    <p class="text-xs/5 opacity-75">{$t('geo_personal_info')}</p>
    {#if saved}
      <label class="flex items-center gap-2 text-red-600"
        ><input type="checkbox" bind:checked={remove} />{$t('geo_personal_delete')}</label
      >
    {/if}
    {#if error}<p role="alert" class="text-red-500">{$t('geo_personal_error')}</p>{/if}
  </div>
</FormModal>
