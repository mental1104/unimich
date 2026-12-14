<script lang="ts">
  import Combobox, { type ComboBoxOption } from '#lib/components/shared-components/Combobox.svelte';
  import DateInput from '#lib/elements/DateInput.svelte';
  import DurationInput from '#lib/elements/DurationInput.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { eventManager } from '#lib/managers/event-manager.svelte.ts';
  import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
  import { getPreferredTimeZone, getTimezones, toIsoDate } from '#lib/modals/timezone-utils.ts';
  import { getOwnedAssetsWithWarning } from '#lib/utils/asset-utils.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { updateAssets } from '@immich/sdk';
  import { Field, FormModal, Label, Switch } from '@immich/ui';
  import { mdiCalendarEdit } from '@mdi/js';
  import { DateTime } from 'luxon';
  import { t } from 'svelte-i18n';

  interface Props {
    initialDate?: DateTime;
    initialTimeZone?: string;
    assets: TimelineAsset[];
    onClose: (success: boolean) => void;
  }
  let { initialDate = DateTime.now(), initialTimeZone, assets, onClose }: Props = $props();

  let showRelative = $state(false);
  let selectedDuration = $state(0);
  let selectedDate = $state(initialDate.toFormat("yyyy-MM-dd'T'HH:mm:ss.SSS"));
  // 偏移模式只有明确选择了时区才换区，不沿用绝对时间的默认值。
  let relativeZone = $state<ComboBoxOption>();
  const relativeZones = $derived(getTimezones(initialDate.toFormat("yyyy-MM-dd'T'HH:mm:ss")));
  const timezones = $derived(getTimezones(selectedDate, initialTimeZone));
  let selectedOption = $state(getPreferredTimeZone(initialDate, initialTimeZone, timezones));

  const updateSelectedDate = (value: string) => {
    selectedDate = value;
    selectedOption = getPreferredTimeZone(initialDate, initialTimeZone, timezones, selectedOption);
  };

  const disabled = $derived(
    showRelative
      ? !selectedDuration && !relativeZone
      : !selectedOption?.valid || !DateTime.fromISO(selectedDate, { zone: selectedOption.value }).isValid,
  );

  const onSubmit = async () => {
    if (disabled) return;
    const ids = getOwnedAssetsWithWarning(assets, authManager.user);
    if (ids.length === 0) return;
    try {
      const change = showRelative
        ? { dateTimeRelative: selectedDuration, ...(relativeZone && { timeZone: relativeZone.value }) }
        : { dateTimeOriginal: toIsoDate(selectedDate, selectedOption) };
      await updateAssets({ assetBulkUpdateDto: { ids, ...change } });
      eventManager.emit('PhotosChanged', ids, { dateChanged: true });
      onClose(true);
    } catch (error) {
      handleError(error, $t('errors.unable_to_change_date'));
      onClose(false);
    }
  };
</script>

<FormModal
  title={$t('edit_date_and_time')}
  icon={mdiCalendarEdit}
  onClose={() => onClose(false)}
  {onSubmit}
  submitText={$t('confirm')}
  {disabled}
  size="small"
>
  <Field label={$t('edit_date_and_time_by_offset')}>
    <Switch data-testid="edit-by-offset-switch" bind:checked={showRelative} class="mb-2" />
  </Field>
  {#if showRelative}
    <Label for="relativedatetime" class="mb-1 block">{$t('offset')}</Label>
    <DurationInput class="mb-2 immich-form-input w-full" id="relativedatetime" bind:value={selectedDuration} />
    <Combobox
      bind:selectedOption={relativeZone}
      label={$t('timezone')}
      options={relativeZones}
      placeholder={$t('keep')}
    />
  {:else}
    <Label for="datetime" class="mb-1 block">{$t('date_and_time')}</Label>
    <DateInput
      class="mb-2 immich-form-input w-full"
      id="datetime"
      type="datetime-local"
      bind:value={() => selectedDate, updateSelectedDate}
    />
    <Combobox bind:selectedOption label={$t('timezone')} options={timezones} placeholder={$t('search_timezone')} />
  {/if}
</FormModal>
