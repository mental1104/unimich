<script lang="ts">
  import { TreeNode } from '#lib/utils/tree-utils.ts';
  import { Breadcrumbs, ControlBar, ControlBarHeader, IconButton } from '@immich/ui';
  import { mdiArrowLeft, mdiArrowUpLeft } from '@mdi/js';
  import { t } from 'svelte-i18n';

  type Props = {
    rootHref?: string;
    node: TreeNode;
    getLink: (path: string) => string;
    title: string;
    icon: string;
  };

  const { rootHref, node, getLink, title, icon }: Props = $props();

  const items = $derived([
    { icon, title, href: getLink('') },
    ...node.parents.map((parent) => ({ title: parent.value, href: getLink(parent.path) })),
    { title: node.value },
  ]);
</script>

<ControlBar>
  <ControlBarHeader class="flex-row gap-4">
    <IconButton
      shape="round"
      color="secondary"
      variant="ghost"
      icon={node.parent || !rootHref ? mdiArrowUpLeft : mdiArrowLeft}
      aria-label={node.parent || !rootHref ? $t('to_parent') : $t('back')}
      href={node.parent ? getLink(node.parent.path) : rootHref}
      disabled={!node.parent && !rootHref}
    />
    <Breadcrumbs {items} class="[&_a]:text-primary" />
  </ControlBarHeader>
</ControlBar>
