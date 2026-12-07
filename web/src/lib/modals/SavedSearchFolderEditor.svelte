<script lang="ts">
  import { executeMutation } from '#lib/queries/client.ts';
  import { searchFolderMutation, type SearchPresetFolder } from '#lib/queries/search-preset.query.ts';
  import { Button, Field, Input, Modal, ModalBody } from '@immich/ui';
  import { t } from 'svelte-i18n';

  /** 编辑单个一级文件夹的名称；成功回调关闭弹框，失败保持输入。 */
  type Props = { folder?: SearchPresetFolder; onClose: () => void };
  const { folder, onClose }: Props = $props();
  let name = $state(folder?.name ?? '');
  let busy = $state(false);
  let deleting = $state(false);
  /** @returns 删除文件夹后规则回未分组；失败保留弹框。 */
  async function remove() {
    if (!folder) return;
    busy = true;
    try {
      await executeMutation(searchFolderMutation, [{ method: 'DELETE', id: folder.id }], { onSuccess: onClose });
    } finally {
      busy = false;
    }
  }
  /** @returns 保存当前账号的名称；服务端检查名称唯一性，失败由统一toast处理。 */
  async function save() {
    busy = true;
    try {
      await executeMutation(
        searchFolderMutation,
        [{ method: folder ? 'PATCH' : 'POST', id: folder?.id, name: name.trim() }],
        { onSuccess: onClose },
      );
    } finally {
      busy = false;
    }
  }
</script>

<Modal
  title={$t(folder ? 'saved_searches_rename_folder' : 'saved_searches_new_folder')}
  size="small"
  onClose={() => {
    if (!busy) onClose();
  }}
>
  <ModalBody>
    <form
      class="flex flex-col gap-4 p-5"
      onsubmit={(event) => {
        event.preventDefault();
        void save();
      }}
    >
      <Field label={$t('saved_searches_folder_name')}
        ><Input disabled={busy} bind:value={name} maxlength={100} required /></Field
      >
      {#if deleting}<div role="alert" class="flex flex-wrap gap-2 text-sm">
          <p>{$t('saved_searches_folder_delete')}</p>
          <Button color="danger" size="small" disabled={busy} onclick={remove}>{$t('confirm')}</Button>
        </div>{/if}
      <div class="flex justify-end gap-2">
        {#if folder}<Button variant="ghost" color="danger" disabled={busy} onclick={() => (deleting = !deleting)}
            >{$t('delete')}</Button
          >
          <div class="grow"></div>{/if}
        <Button variant="ghost" disabled={busy} onclick={onClose}>{$t('cancel')}</Button><Button
          type="submit"
          disabled={busy || !name.trim()}>{$t('save')}</Button
        >
      </div>
    </form>
  </ModalBody>
</Modal>
