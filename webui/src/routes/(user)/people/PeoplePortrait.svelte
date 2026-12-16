<script lang="ts">
  import ImageThumbnail from '#lib/components/assets/thumbnail/ImageThumbnail.svelte';
  import PersonIndicator from '#lib/components/faces-page/PersonIndicator.svelte';
  import { getPeopleThumbnailUrl } from '#lib/utils.ts';
  import type { PersonResponseDto } from '@immich/sdk';

  let { person, hideNames }: { person: PersonResponseDto; hideNames: boolean } = $props();
</script>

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
