import { eventManager } from '#lib/managers/event-manager.svelte.ts';
import { queryClient } from '#lib/queries/client.ts';
import { getPublicConfigQuery } from '#lib/queries/config-public.query.ts';
import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import { getAdminConfig, getAdminConfigDefaults, updateAdminConfig, type AdminConfigDto } from '@immich/sdk';
import { toastManager } from '@immich/ui';
import { mutationOptions, queryOptions } from '@tanstack/svelte-query';
import { isEqual } from 'lodash-es';

export const getAdminConfigQuery = () =>
  queryOptions({
    queryKey: ['config', 'admin'],
    queryFn: ({ signal }) => getAdminConfig({ signal }),
    gcTime: Infinity,
  });

export const getAdminConfigDefaultsQuery = () =>
  queryOptions({
    queryKey: ['config', 'admin', 'defaults'],
    queryFn: ({ signal }) => getAdminConfigDefaults({ signal }),
  });

export const updateAdminConfigMutation = () =>
  mutationOptions({
    mutationFn: async (update: Partial<AdminConfigDto>) => {
      const config = await getAdminConfig();
      const adminConfigDto = { ...config, ...update };

      if (isEqual(config, adminConfigDto)) {
        return;
      }

      return updateAdminConfig({ adminConfigDto });
    },
    onSuccess: notifyConfigSaved,
    meta: { error: { toast: 'errors.unable_to_save_settings' } },
  });

// 按最新配置只替换一个队列。合并元数据节点中的两个保存操作也要串行，避免相互覆盖。
export const updateConcurrencyMutation = () =>
  mutationOptions({
    scope: { id: 'queue-concurrency' },
    mutationFn: async ({ name, value }: { name: string; value: number }) => {
      const config = await getAdminConfig();
      const jobs: Record<string, { concurrency: number }> = config.job;
      if (!Object.hasOwn(jobs, name)) throw new Error('Queue concurrency unavailable');
      if (jobs[name].concurrency !== value) {
        await updateAdminConfig({
          adminConfigDto: { ...config, job: { ...config.job, [name]: { ...jobs[name], concurrency: value } } },
        });
      }
      const saved = await getAdminConfig();
      const effective: Record<string, { concurrency: number }> = saved.job;
      if (effective[name]?.concurrency !== value) throw new Error('Queue concurrency not applied');
      return saved;
    },
    onSuccess: notifyConfigSaved,
    meta: { error: { toast: 'errors.unable_to_save_settings' } },
  });

async function notifyConfigSaved(config?: AdminConfigDto) {
  if (!config) {
    return;
  }

  queryClient.setQueryData(getAdminConfigQuery().queryKey, config);
  await Promise.all([
    queryClient.invalidateQueries({ queryKey: getUserConfigQuery().queryKey }),
    queryClient.invalidateQueries({ queryKey: getPublicConfigQuery().queryKey }),
  ]);
  eventManager.emit('SystemConfigUpdate', config);

  const $t = await getFormatter();
  toastManager.primary($t('settings_saved'));
}
