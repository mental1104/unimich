-- 结构化拍摄参数与图像统计。两类任务独立刷新，source_revision 表示完整原片身份。
-- 资产 ID 不随换片变化，读取和任务提交共用这个版本判定。普通元数据更新不改变版本。
CREATE FUNCTION fork_capture_revision(a asset)
RETURNS text LANGUAGE sql STABLE AS $$
    SELECT md5(concat_ws('/', a.checksum, a."contentChecksum", a."backupChecksum",
        CASE WHEN a."isExternal" THEN a."originalPath" END, extract(epoch FROM a."fileModifiedAt")))
$$;

CREATE TABLE fork_asset_capture (
    asset_id uuid PRIMARY KEY REFERENCES asset(id) ON DELETE CASCADE,
    source_revision text NOT NULL CHECK (source_revision <> ''),
    extractor_version integer NOT NULL CHECK (extractor_version > 0),
    extracted_at timestamptz NOT NULL DEFAULT now(),

    -- 使用稳定代码，界面自行翻译。保留厂商细分模式以及轴的定义。
    wb_mode text,
    wb_variant text,
    temperature_k smallint CHECK (temperature_k BETWEEN 1000 AND 25000),
    wb_shift_layout text,
    wb_shift_1 numeric(8,4),
    wb_shift_2 numeric(8,4),
    wb_fine_tune_raw text,
    wb_source text,

    compensation_ev numeric(9,5) CHECK (compensation_ev BETWEEN -100 AND 100),
    compensation_source text,
    metering_mode text,
    auto_iso boolean,
    stabilization_mode text,
    picture_profile text,
    focus_mode text,
    af_area_mode text,
    focus_acquired boolean,
    focus_result_source text,
    af_stable boolean,
    af_stable_source text,
    af_confidence integer,
    focus_distance_m numeric(14,4) CHECK (focus_distance_m >= 0),
    focus_near_m numeric(14,4) CHECK (focus_near_m >= 0),
    focus_far_m numeric(14,4) CHECK (focus_far_m >= 0),
    CHECK (focus_near_m <= focus_far_m),
    CHECK ((wb_shift_1 IS NULL AND wb_shift_2 IS NULL) OR wb_shift_layout IS NOT NULL),
    CHECK ((compensation_ev IS NULL) = (compensation_source IS NULL)),
    CHECK ((focus_acquired IS NULL) = (focus_result_source IS NULL)),
    CHECK ((af_stable IS NULL) = (af_stable_source IS NULL))
);

-- 与主行在同一事务内替换。按用途分组编号，允许有编号但尚未校准坐标的 AF 点。
CREATE TABLE fork_asset_capture_region (
    asset_id uuid NOT NULL REFERENCES fork_asset_capture(asset_id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('af_box','af_point','subject')),
    ordinal integer NOT NULL CHECK (ordinal > 0),
    source text NOT NULL CHECK (source <> ''),
    point_code text CHECK (point_code <> ''),
    reference_width integer,
    reference_height integer,
    center_x integer,
    center_y integer,
    width integer,
    height integer,
    diameter integer,
    PRIMARY KEY (asset_id, kind, ordinal),
    CHECK (reference_width > 0 AND reference_height > 0),
    CHECK (center_x >= 0 AND center_x < reference_width
           AND center_y >= 0 AND center_y < reference_height),
    CHECK (width BETWEEN 1 AND reference_width AND height BETWEEN 1 AND reference_height),
    CHECK (diameter BETWEEN 1 AND least(reference_width,reference_height)),
    CHECK (
      (kind='af_point' AND point_code IS NOT NULL
       AND num_nonnulls(reference_width,reference_height,center_x,center_y,width,height,diameter)=0)
      OR
      (kind IN ('af_box','subject') AND point_code IS NULL
       AND num_nonnulls(reference_width,reference_height,center_x,center_y)=4
       AND ((width IS NOT NULL AND height IS NOT NULL AND diameter IS NULL)
            OR (kind='subject' AND width IS NULL AND height IS NULL)))
    )
);

-- 直方图从已经解码的画面生成。仅存当前统计版本，预览任务独立更新。
-- PostgreSQL 的数组声明不保证维度，因此显式验证下界、长度、有效值和计数总和。
CREATE FUNCTION fork_capture_bins_valid(bins integer[], pixels bigint)
RETURNS boolean LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT cardinality(bins)=256 AND array_ndims(bins)=1 AND array_lower(bins,1)=1
       AND count(v)=256 AND min(v)>=0 AND sum(v)=pixels
    FROM unnest(bins) AS u(v)
$$;

CREATE TABLE fork_asset_histogram (
    asset_id uuid PRIMARY KEY REFERENCES asset(id) ON DELETE CASCADE,
    source_revision text NOT NULL CHECK (source_revision <> ''),
    pixel_source text NOT NULL CHECK (pixel_source IN ('original','embedded','preview')),
    color_space text NOT NULL CHECK (color_space IN ('srgb','p3')),
    algorithm_version integer NOT NULL CHECK (algorithm_version > 0),
    width integer NOT NULL CHECK (width > 0),
    height integer NOT NULL CHECK (height > 0),
    -- 完全透明像素不参与统计，像素总数可以小于画幅面积。
    pixel_count bigint NOT NULL CHECK (pixel_count > 0 AND pixel_count <= width::bigint * height),
    luma_bins integer[] NOT NULL CHECK (fork_capture_bins_valid(luma_bins,pixel_count)),
    red_bins integer[] NOT NULL CHECK (fork_capture_bins_valid(red_bins,pixel_count)),
    green_bins integer[] NOT NULL CHECK (fork_capture_bins_valid(green_bins,pixel_count)),
    blue_bins integer[] NOT NULL CHECK (fork_capture_bins_valid(blue_bins,pixel_count)),
    -- 下标 1 对应色阶 0，下标 256 对应色阶 255。两项占比均在 0 到 1 之间。
    luma0_ratio double precision GENERATED ALWAYS AS
      (luma_bins[1]::double precision / nullif(pixel_count,0)) STORED,
    luma255_ratio double precision GENERATED ALWAYS AS
      (luma_bins[256]::double precision / nullif(pixel_count,0)) STORED
);

-- 保留可用于组合筛选的部分索引，直方图按统计口径分组比较。
CREATE INDEX fork_capture_temperature_idx ON fork_asset_capture (temperature_k,asset_id)
    WHERE temperature_k IS NOT NULL;
CREATE INDEX fork_capture_focus_miss_idx ON fork_asset_capture (focus_mode,asset_id)
    WHERE focus_acquired IS FALSE;
CREATE INDEX fork_capture_ev_idx ON fork_asset_capture (compensation_ev,asset_id)
    WHERE compensation_ev IS NOT NULL;
CREATE INDEX fork_capture_point_idx ON fork_asset_capture_region (point_code,asset_id)
    WHERE kind='af_point';
CREATE INDEX fork_histogram_bright_idx ON fork_asset_histogram
    (pixel_source,color_space,algorithm_version,luma255_ratio,asset_id);
