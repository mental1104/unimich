<script lang="ts">
  import { Route } from '#lib/route.ts';
  import { getPersonActions } from '#lib/services/person.service.ts';
  import { type PersonResponseDto } from '@immich/sdk';
  import { ContextMenuButton } from '@immich/ui';
  import { mdiAccountMultipleCheckOutline, mdiAccountOff } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import PeoplePortrait from './PeoplePortrait.svelte';
  import { showPersonMenu } from './person-menu.ts';

  type Props = {
    hideNames: boolean;
    ratings?: string | undefined;
    person: PersonResponseDto;
    onIgnore: () => void;
    onMergePeople: () => void;
  };

  let { hideNames, ratings, person, onIgnore, onMergePeople }: Props = $props();

  const { Timeline, Edit, HidePerson, Favorite, Unfavorite, Access } = $derived(getPersonActions($t, person));

  const items = $derived([
    Edit,
    Timeline,
    { title: $t('ignore_people'), icon: mdiAccountOff, onAction: onIgnore },
    HidePerson,
    {
      icon: mdiAccountMultipleCheckOutline,
      title: $t('merge_people'),
      onAction: onMergePeople,
    },
    Favorite,
    Unfavorite,
    Access,
  ]);
</script>

<div id="people-card" class="relative" role="group">
  <a
    href={Route.viewPerson(person, { previousRoute: page.url.pathname + page.url.search, ratings })}
    draggable="false"
    class="group"
    oncontextmenu={(event) => showPersonMenu(event, items, $t('show_person_options'))}
  >
    <PeoplePortrait {person} {hideNames} />
    <div class="absolute inset-e-2 top-2 opacity-0 group-hover:opacity-100 focus-within:opacity-100">
      <ContextMenuButton
        variant="filled"
        class="icon-white-drop-shadow"
        translations={{ open_menu: $t('show_person_options') }}
        {items}
      />
    </div>
  </a>
</div>
