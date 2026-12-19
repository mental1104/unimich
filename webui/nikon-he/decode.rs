use std::cell::{Cell, RefCell};

// 每个 Worker 独占实例，单次处理后全部回收。WASM 只接收内存中的原片。
thread_local! {
    static EXPOSURE: Cell<f32> = const { Cell::new(0.0) };
    static BUFFER: RefCell<Vec<u8>> = const { RefCell::new(Vec::new()) };
}

#[unsafe(no_mangle)]
pub extern "C" fn allocate(len: usize) -> *mut u8 {
    BUFFER.with_borrow_mut(|buf| {
        buf.resize(len, 0);
        buf.as_mut_ptr()
    })
}

#[unsafe(no_mangle)]
pub extern "C" fn convert() -> usize {
    BUFFER.with_borrow_mut(|buf| {
        let Ok(header) = ticoraw::inspect_nef(buf) else {
            return 0;
        };
        if header.codec != ticoraw::RawCodec::TicoRaw
            || header.width.saturating_mul(header.height) > 52_000_000
        {
            return 0;
        }
        let Ok(mut raw) = ticoraw::decode_nef(buf) else {
            return 0;
        };
        // LibRaw 不会自动套用 DNG 默认裁剪及基准曝光。按拍摄时的有效区域
        // 原位裁剪，若起点为奇数，同时平移 2×2 CFA 与黑电平，使各通道对齐。
        if let Some(crop) = raw.crop.take() {
            let image = &mut raw.image;
            for y in 0..crop.height {
                let start = (crop.y + y) * image.width + crop.x;
                image.pixels.copy_within(start..start + crop.width, y * crop.width);
            }
            image.pixels.truncate(crop.width * crop.height);
            image.width = crop.width;
            image.height = crop.height;
            let shift = (crop.y % 2) * 2 + crop.x % 2;
            raw.color.cfa_pattern = std::array::from_fn(|i| raw.color.cfa_pattern[i ^ shift]);
            raw.color.black_level = std::array::from_fn(|i| raw.color.black_level[i ^ shift]);
        }
        if let Some((num, den)) = raw.baseline_exposure {
            EXPOSURE.set(num as f32 / den as f32);
        }
        // 使用无损的 Bayer 数据和拍摄元数据进入 LibRaw，不读取内嵌 JPEG。
        let Ok(dng) = ticoraw::dng::encode_uncompressed_dng(&raw) else {
            return 0;
        };
        *buf = dng;
        buf.len()
    })
}

#[unsafe(no_mangle)]
pub extern "C" fn output() -> *const u8 {
    BUFFER.with_borrow(|buf| buf.as_ptr())
}

#[unsafe(no_mangle)]
pub extern "C" fn exposure() -> f32 {
    EXPOSURE.get()
}
