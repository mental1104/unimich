/** 自有界面的产品名称；协议、存储键与上游项目名称保持原样。 */
export const productName = 'Unimich';

/** Web 专用文案树；不修改与官方移动端共享的翻译源。 */
export type BrandMessages = { [key: string]: string | BrandMessages };

/** 仅覆盖本产品页面文案，购买、官方资源、Android 客户端和 My Immich 保留上游归属。 */
const productKeys = new Set([
  'admin.asset_offline_description',
  'admin.backup_onboarding_description',
  'admin.backup_onboarding_footer',
  'admin.backups_hide_reminder_description',
  'admin.confirm_delete_library_assets',
  'admin.maintenance_integrity_checksum_mismatch_description',
  'admin.maintenance_integrity_missing_file_description',
  'admin.maintenance_integrity_untracked_file_description',
  'admin.maintenance_restore_backup_description',
  'admin.maintenance_restore_backup_different_version',
  'admin.maintenance_settings_description',
  'admin.notification_email_from_address_description',
  'admin.storage_template_option_none_description',
  'admin.theme_custom_css_settings_description',
  'admin.theme_settings_description',
  'advanced_settings_proxy_headers_subtitle',
  'asset_offline_description',
  'empty_trash_confirmation',
  'immich_logo',
  'maintenance_description',
  'media_ai_catalog.open_asset',
  'media_ai_review_unavailable',
  'ocr_body',
  'passkeys_on_server',
  'passkeys_on_server_description',
  'photo_edit_confirm',
  'recently_added_description',
  'search_type_description',
  'upload_to_immich',
  'welcome_to_immich',
  'whats_new_settings_subtitle',
]);

/** 为 messages 创建 Web 品牌副本；path 仅跟踪翻译键，不接受用户资料或 API 响应。 */
export function brandMessages(messages: BrandMessages, path = ''): BrandMessages {
  return Object.fromEntries(
    Object.entries(messages).map(([key, value]) => {
      const qualified = path ? `${path}.${key}` : key;
      return [
        key,
        typeof value === 'string'
          ? productKeys.has(qualified)
            ? value.replaceAll('Immich', productName)
            : value
          : brandMessages(value, qualified),
      ];
    }),
  );
}
