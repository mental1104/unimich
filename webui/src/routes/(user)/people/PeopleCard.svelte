<script lang="ts">
  import ImageThumbnail from '#lib/components/assets/thumbnail/ImageThumbnail.svelte';
  import PersonIndicator from '#lib/components/faces-page/PersonIndicator.svelte';
  import { Route } from '#lib/route.ts';
  import { getPersonActions } from '#lib/services/person.service.ts';
  import { getPeopleThumbnailUrl } from '#lib/utils.ts';
  import { type PersonResponseDto } from '@immich/sdk';
  import { ContextMenuButton, menuManager } from '@immich/ui';
  import { mdiAccountMultipleCheckOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';

  type Props = {
    hideNames: boolean;
    ratings?: string | undefined;
    person: PersonResponseDto;
    onMergePeople: () => void;
  };

  let { hideNames, ratings, person, onMergePeople }: Props = $props();

  const { Timeline, Edit, HidePerson, Favorite, Unfavorite, Access } = $derived(getPersonActions($t, person));

  const items = $derived([
    Edit,
    Timeline,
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

  // 复用当前人物的三点菜单，仅在右键时创建定位点，避免为整页人物常驻额外节点。
  const oncontextmenu = async (event: MouseEvent) => {
    if (event instanceof PointerEvent && event.pointerType === 'touch') return;
    event.preventDefault();
    event.stopPropagation();
    const anchor = document.createElement('span');
    anchor.className = 'pointer-events-none fixed size-0';
    anchor.style.left = event.clientX + 'px';
    anchor.style.top = event.clientY + 'px';
    document.body.append(anchor);
    try {
      await menuManager.show({ target: anchor, items, 'aria-label': $t('show_person_options') });
    } finally {
      anchor.remove();
    }
  };
</script>

<div id="people-card" class="relative" role="group">
  <a
    href={Route.viewPerson(person, { previousRoute: Route.people(), ratings })}
    draggable="false"
    class="group"
    {oncontextmenu}
  >
    <div class="@container relative size-full rounded-xl brightness-95 filter">
      <ImageThumbnail
        shadow
        url={getPeopleThumbnailUrl(person)}
        altText={person.name}
        title={hideNames ? null : person.name}
        widthStyle="100%"
        circle
        preload={false}
      />
      <PersonIndicator {person} />
    </div>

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
