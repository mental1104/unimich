import english from '#i18n/en.json';
import chinese from '#i18n/zh_Hans.json';
import { brandMessages } from '#lib/brand.ts';

/** 实际中英文登录和管理文案采用新品牌，官方资源与共享翻译源保持上游名称。 */
it('brands product messages without changing upstream attribution or shared resources', () => {
  for (const source of [english, chinese]) {
    const branded = brandMessages(source);
    expect(branded.welcome_to_immich).toContain('Unimich');
    expect(branded.immich_logo).toContain('Unimich');
    expect(branded.official_immich_resources).toEqual(source.official_immich_resources);
    expect(branded.purchase_panel_info_1).toEqual(source.purchase_panel_info_1);
    expect(branded.obtainium_configurator_instructions).toEqual(source.obtainium_configurator_instructions);
    expect(branded.my_immich_title).toEqual(source.my_immich_title);
    expect(source.welcome_to_immich).toContain('Immich');
  }
});

/** ICU 参数、富文本与外部 URL 不参与重命名，避免损坏翻译格式或生成新的资源地址。 */
it('preserves placeholders and unrelated values', () => {
  const source = {
    upload_to_immich: 'Upload to Immich ({count})',
    admin: { backup_onboarding_footer: 'Immich <link>documentation</link>' },
    external_url: 'https://immich.app',
    custom_text: 'Immich is an upstream project',
  };
  expect(brandMessages(source)).toEqual({
    upload_to_immich: 'Upload to Unimich ({count})',
    admin: { backup_onboarding_footer: 'Unimich <link>documentation</link>' },
    external_url: source.external_url,
    custom_text: source.custom_text,
  });
});
