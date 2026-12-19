"""Build a caption and ordered record for one verified annual Lightroom export."""
import math
import re
import uuid

LABELS = dict(Exposure2012='曝光', Contrast2012='对比度', Highlights2012='高光',
              Shadows2012='阴影', Whites2012='白色色阶', Blacks2012='黑色色阶',
              Texture='纹理', Clarity2012='清晰度', Dehaze='去朦胧', Vibrance='自然饱和度',
              Saturation='饱和度', LuminanceSmoothing='明亮度降噪', Sharpness='锐化数量',
              SharpenEdgeMasking='锐化蒙版', ColorNoiseReduction='颜色降噪', Tint='色调',
              Temperature='色温', ConvertToGrayscale='转为黑白', CropAngle='裁切角度',
              SplitToningShadowHue='阴影色相', SplitToningShadowSaturation='阴影饱和度',
              SplitToningHighlightHue='高光色相', SplitToningHighlightSaturation='高光饱和度')
for channel, name in zip('Red Orange Yellow Green Aqua Blue Purple Magenta'.split(), '红橙黄绿青蓝紫洋'):
    for kind, label in [('Hue', '色相'), ('Saturation', '饱和度'), ('Luminance', '明亮度')]:
        LABELS[kind+'Adjustment'+channel] = ('洋红' if name == '洋' else name)+'色'+label
CROP = ('CropLeft', 'CropTop', 'CropRight', 'CropBottom')


def preferred(candidates):
    """Choose within an already matched exposure. Missing RAW files require retry."""
    rank = {'nef': 3, 'dng': 2, 'jpg': 1, 'jpeg': 1}
    valid = [r for r in candidates if r['ext'].lower() in rank]
    if not valid:
        raise ValueError('No NEF, DNG or JPEG in this exposure')
    return max(valid, key=lambda r: (rank[r['ext'].lower()], r['width'] * r['height'],
                                     r['fileSizeInByte']))


def number(v):
    if isinstance(v, bool):
        return '开' if v else '关'
    if not isinstance(v, (float, int)) or not math.isfinite(v):
        raise ValueError('Invalid Lightroom value')
    return f'{v:.6g}'


def settings_text(values):
    parts = []
    for k, v in values.items():
        if k not in CROP:
            parts.append(LABELS.get(k, k)+' '+number(v)+(' EV' if k == 'Exposure2012' else ''))
    edges = [name+' '+number(values[k]*100)+'%' for name, k in zip('左上右下', CROP) if k in values]
    if edges:
        parts.append('裁切边界（原始坐标，'+ '、'.join(edges)+'）')
    return '，'.join(parts)


def history(meta, receipt, passes):
    """Passes in chronological order, each with verified settings from one SDK call."""
    if meta['source'] != receipt['source'] or meta['edit'] != receipt['edit']:
        raise ValueError('Receipt mismatch')
    if uuid.UUID(receipt['version']) == uuid.UUID(meta['source']):
        raise ValueError('Never describe the source')
    if not passes or passes[-1]['edit'] != meta['edit']:
        raise ValueError('Incomplete edit chain')
    notes = re.sub(r'前稿 [0-9a-f-]{36}', '', meta['notes']).strip().rstrip('。')
    title = f"《{meta['style']}》\n修片思路　{notes}。"
    steps = []
    for index, p in enumerate(passes):
        if p['source'] != meta['source'] or not p['settings']:
            raise ValueError('Invalid edit chain')
        if index and passes[index-1]['createdAt'] >= p['createdAt']:
            raise ValueError('Out-of-order edits')
        saved = p['settings']
        if index:
            saved = {k: v for k, v in saved.items() if p['before'].get(k) != v}
        text = ('批量调整' if not index else '复看后再调整')+'，'+settings_text(saved) if saved else '沿用上次参数'
        steps.extend([dict(action='snapshotBefore', edit=p['edit'], text='保存调整前快照'),
                      dict(action='apply', edit=p['edit'], text=text, settings=p['settings'],
                           before=p['before'], createdAt=p['createdAt']),
                      dict(action='snapshotAfter', edit=p['edit'], text='核对参数并保存调整后快照')])
        exp = p['export']
        if exp['format'] != 'JPEG' or exp['resize']:
            raise ValueError('Unexpected annual export')
        steps.append(dict(action='export', edit=p['edit'], export=exp,
                          text=f"导出 {exp['colorSpace']} JPEG，质量 {exp['quality']:.0%}，不缩放"))
    caption = title+f"\n\nLightroom 操作顺序（{meta['extension'].upper()} 原片）\n"
    caption += '\n'.join(f"{i}. {step['text']}。" for i, step in enumerate(steps, 1))
    return dict(schema=1, source=meta['source'], version=receipt['version'], edit=meta['edit'],
                style=meta['style'], rationale=notes, steps=steps, description=caption)
