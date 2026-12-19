<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { handleUpdatePerson, loadPersonGroup } from '#lib/services/person.service.ts';
  import { PersonUpdateStrategy, type PersonResponseDto } from '@immich/sdk';
  import { Checkbox, DatePicker, Field, FormModal, HStack, HelperText, Input, Label, Stack } from '@immich/ui';
  import { mdiPencilOutline } from '@mdi/js';
  import { DateTime } from 'luxon';
  import { onMount, untrack } from 'svelte';
  import { t } from 'svelte-i18n';

  type Props = {
    person: PersonResponseDto;
    onClose: () => void;
  };

  const { person, onClose }: Props = $props();

  const user = authManager.user.id;
  let saved = untrack(() => ({
    name: person.name,
    birthDate: person.birthDate,
    onlyForMe: authManager.preferences.people?.updateStrategy !== PersonUpdateStrategy.Everyone,
  }));
  let name = $state(saved.name);
  let birthDate = $state(saved.birthDate);
  let onlyForMe = $state(saved.onlyForMe);
  let group = $state.raw<Awaited<ReturnType<typeof loadPersonGroup>>>();
  let heading = $state('');
  let loading = $state(true);
  let busy = $state(false);
  let error = $state('');
  let profileSaved = false;

  async function loadGroup() {
    loading = true;
    group = await loadPersonGroup(person.id);
    heading = group?.headings[person.id] ?? '';
    loading = false;
  }
  onMount(() => {
    void loadGroup();
  });

  const onSubmit = async () => {
    if (busy || user !== authManager.user.id) return;
    busy = true;
    error = '';
    try {
      // 资料与个人分组独立保存，分组失败重试时跳过已成功的资料更新。
      if (name !== saved.name || birthDate !== saved.birthDate || onlyForMe !== saved.onlyForMe) {
        const response = await handleUpdatePerson({
          id: person.id,
          name,
          birthDate,
          userId: onlyForMe ? user : undefined,
        });
        if (!response) return;
        saved = { name, birthDate, onlyForMe };
        profileSaved = true;
      }
      if (group && heading.trim() !== (group.headings[person.id] ?? '')) {
        try {
          await group.save(heading.trim());
        } catch {
          error = $t(profileSaved ? 'person_edit_group_partial' : 'errors.unable_to_save_settings');
          return;
        }
      }
      onClose();
    } finally {
      busy = false;
    }
  };
</script>

<FormModal
  title={$t('edit_person')}
  size="small"
  icon={mdiPencilOutline}
  onClose={() => {
    if (!busy) onClose();
  }}
  {onSubmit}
  submitText={$t('submit')}
>
  <div inert={busy}>
    <Stack gap={6}>
      <Field label={$t('name')}>
        <Input bind:value={name} />
      </Field>

      <div class="space-y-2">
        {#if loading}
          <p class="text-sm text-subtle" role="status">{$t('people_heading_name')} · {$t('loading')}</p>
        {:else if group}
          <Field label={$t('people_heading_name')}>
            <Input bind:value={heading} maxlength={60} placeholder={$t('people_heading_placeholder')} />
            <HelperText>{$t('people_heading_hint')}</HelperText>
          </Field>
          <div class="flex max-h-28 flex-wrap gap-2 overflow-y-auto">
            {#each group.choices as choice (choice)}
              <button
                type="button"
                aria-pressed={heading.trim() === choice}
                class="max-w-full truncate rounded-full bg-subtle px-3 py-1 text-sm hover:text-immich-primary aria-pressed:bg-immich-primary/10 aria-pressed:text-immich-primary dark:hover:text-immich-dark-primary dark:aria-pressed:text-immich-dark-primary"
                onclick={() => (heading = choice)}>{choice}</button
              >
            {/each}
            {#if heading.trim()}
              <button class="text-sm text-subtle hover:underline" type="button" onclick={() => (heading = '')}
                >{$t('people_heading_clear')}</button
              >
            {/if}
          </div>
        {:else}
          <p class="text-sm text-subtle">
            {$t('person_edit_group_unavailable')}
            <button type="button" class="underline" onclick={loadGroup}>{$t('retry')}</button>
          </p>
        {/if}
        {#if error}<p role="alert" class="text-sm text-danger">{error}</p>{/if}
      </div>

      <Field label={$t('date_of_birth')}>
        <DatePicker
          bind:value={
            () => (birthDate ? DateTime.fromISO(birthDate) : undefined), (value) => (birthDate = value?.toISO() ?? null)
          }
          maxDate={DateTime.now()}
        />
        <HelperText>{$t('birthdate_set_description')}</HelperText>
      </Field>

      {#if person.otherPeople.length > 0}
        <div>
          <HStack gap={4}>
            <Checkbox id="only-for-me-checkbox" color="secondary" size="small" bind:checked={onlyForMe} />
            <Label label={$t('person_edit_only_change_for_me')} size="small" for="only-for-me-checkbox" />
          </HStack>
          <HelperText>{$t('person_edit_only_change_for_me_description')}</HelperText>
        </div>
      {/if}
    </Stack>
  </div>
</FormModal>
