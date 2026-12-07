import { getGameScreenshotCaptureDate } from 'src/utils/game-screenshot-date.js';

/** 合成文件名覆盖各类来源、拷贝后缀、无效日期与相机照片保护，不读取私有图库。 */
describe(getGameScreenshotCaptureDate.name, () => {
  it.each([
    ['20240225201335_1.jpg', 'steam_filename', '2024-02-25T20:13:35.000'],
    ['123456_20240225201335_1.png', 'steam_filename', '2024-02-25T20:13:35.000'],
    ['IMG_123456_20240225201335_1_2.PNG', 'steam_filename', '2024-02-25T20:13:35.000'],
    ['123456_20240225201335_1 (3).png', 'steam_filename', '2024-02-25T20:13:35.000'],
    ['Game Title 2024_2_25 20_13_35.png', 'gamebar_filename', '2024-02-25T20:13:35.000'],
    ['Game Title 2024_2_25 0_3_5 (1).png', 'gamebar_filename', '2024-02-25T00:03:05.000'],
    ['2024022520133599-0123456789abcdef0123456789abcdef.jpg', 'switch_filename', '2024-02-25T20:13:35.990'],
    ['20240229235959_1.jpg', 'steam_filename', '2024-02-29T23:59:59.000'],
    ['2024-02-25_20-13-35.123_Synthetic.bmp', 'desktop_screenshot_filename', '2024-02-25T20:13:35.123'],
    ['Synthetic - 2024-02-25T201335.123.jpg', 'desktop_screenshot_filename', '2024-02-25T20:13:35.123'],
    ['Screenshot_20240225_201335_01.png', 'desktop_screenshot_filename', '2024-02-25T20:13:35.000'],
    ['Screenshot_20240225-201335.png', 'desktop_screenshot_filename', '2024-02-25T20:13:35.000'],
    ['1234567890123456789_20240225201335_1.png', 'steam_filename', '2024-02-25T20:13:35.000'],
    ['Screenshot-20240225201335_1-.jpg', 'steam_filename', '2024-02-25T20:13:35.000'],
    ['Synthetic Game-20240225201335_1-.jpg', 'steam_filename', '2024-02-25T20:13:35.000'],
    ['1234567_20240225201335_1 2.jpg', 'steam_filename', '2024-02-25T20:13:35.000'],
    ['IMG_20240225_201335.jpg', 'desktop_screenshot_filename', '2024-02-25T20:13:35.000'],
    ['photomode_20240225_201335.png', 'desktop_screenshot_filename', '2024-02-25T20:13:35.000'],
    ['photomode_25022024_201335.png', 'desktop_screenshot_filename', '2024-02-25T20:13:35.000'],
    ['photomode_29022024_000001 (2).PNG', 'desktop_screenshot_filename', '2024-02-29T00:00:01.000'],
    ['photomode_01022024_201335_1.jpg', 'desktop_screenshot_filename', '2024-02-01T20:13:35.000'],
  ])('reads %s without using filesystem dates', (name, source, localIso) => {
    expect(getGameScreenshotCaptureDate(name)).toMatchObject({ source, localIso });
  });
  it.each([
    '20230229235959_1.jpg',
    '20240230235959_1.jpg',
    '20241301235959_1.jpg',
    '20240225246000_1.jpg',
    '20240225201360_1.jpg',
    '20240225201335.jpg',
    'HNI_0001.JPG',
    'IMG_0001.png',
    'photo.png',
    '1700000000.png',
    '20240225201335_1.mp4',
    '2024-02-30_20-13-35.123_Test.bmp',
    'Screenshot_20240225_251335.png',
    '2024-02-25_20-13.png',
    '2024-02-25_20-13-35.123_Test.mp4',
    'photomode_29022023_201335.png',
    'photomode_31042024_201335.png',
    'photomode_25022024_241335.png',
    'photomode_25022024_201360.png',
    'photomode_25022024_201335.mp4',
    'Nintendo 3DS-2024-02-25-.jpg',
  ])('does not invent a date for %s', (name) => {
    expect(getGameScreenshotCaptureDate(name)).toBeUndefined();
  });
  it('keeps camera metadata authoritative and permits Nintendo screenshot metadata', () => {
    const name = '20240225201335_1.jpg';
    expect(getGameScreenshotCaptureDate(name, { make: 'Camera Maker' })).toBeUndefined();
    expect(getGameScreenshotCaptureDate(name, { model: 'Camera Model' })).toBeUndefined();
    expect(getGameScreenshotCaptureDate(name, { make: 'Nintendo co., ltd' })).toBeDefined();
  });
});
