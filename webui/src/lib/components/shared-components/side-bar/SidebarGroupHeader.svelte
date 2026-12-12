<script lang="ts">
  import { Icon } from '@immich/ui';
  import { mdiChevronDown, mdiChevronRight } from '@mdi/js';

  interface Props {
    title: string;
    href: string;
    icon: string;
    flipped?: boolean;
    active: boolean;
    toggleLabel: string;
    controls: string;
    expanded: boolean;
  }

  let { title, href, icon, flipped = false, active, toggleLabel, controls, expanded = $bindable() }: Props = $props();
</script>

<div class="flex items-center rounded-e-full hover:bg-subtle">
  <a
    {href}
    aria-current={active ? 'page' : undefined}
    class="flex min-w-0 grow items-center gap-4 rounded-e-full py-3 ps-5 text-sm font-medium hover:text-primary"
    class:text-primary={active}
  >
    <Icon {icon} {flipped} size="1.375em" class="shrink-0" />
    <span class="truncate">{title}</span>
  </a>
  <button
    type="button"
    class="rounded-full p-3 hover:text-primary"
    aria-label={toggleLabel}
    aria-expanded={expanded}
    aria-controls={expanded ? controls : undefined}
    onclick={() => (expanded = !expanded)}
  >
    <Icon icon={expanded ? mdiChevronDown : mdiChevronRight} size="18" />
  </button>
</div>
