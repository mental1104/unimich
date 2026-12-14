package capture

import (
	"math"
	"strconv"
	"strings"
)

type values map[string]string
type profile struct{ makeName, model, layout string }

var (
	nikon     = profile{makeName: "Nikon"}
	apple     = profile{makeName: "Apple"}
	canon     = profile{makeName: "Canon"}
	eos200DII = profile{makeName: "Canon", model: "CANON EOS 200D II"}
	eosM6II   = profile{makeName: "Canon", model: "CANON EOS M6 MARK II"}
	eos7DII   = profile{makeName: "Canon", model: "CANON EOS 7D MARK II"}
	sony      = profile{makeName: "Sony"}
	a7IV      = profile{makeName: "Sony", model: "ILCE-7M4"}
	a7V       = profile{makeName: "Sony", model: "ILCE-7M5"}
	z5II      = profile{"Nikon", "NIKON Z5_2", "0402"}
	z5        = profile{"Nikon", "NIKON Z 5", "0301"}
	z6II      = profile{"Nikon", "NIKON Z 6_2", "0301"}
)

// 这里仅保留需特殊分派的机型，避免原样复制任意设备描述。
var models = map[profile]int32{
	{makeName: z5II.makeName, model: z5II.model}: CurrentVersion,
	{makeName: z5.makeName, model: z5.model}:     3,
	{makeName: z6II.makeName, model: z6II.model}: 3,
	eos7DII: 3,
	a7IV:    2, a7V: 2,
	eos200DII: 2, eosM6II: 2,
}

func knownMake(s string) string {
	switch strings.ToUpper(s) {
	case "NIKON", "NIKON CORPORATION":
		return nikon.makeName
	case "APPLE":
		return apple.makeName
	case "CANON":
		return canon.makeName
	case "SONY":
		return sony.makeName
	case "DJI":
		return "DJI"
	}
	return ""
}

func knownModel(s string) string {
	n := strings.ToUpper(s)
	for p := range models {
		if p.model == n {
			return n
		}
	}
	return ""
}

// Version 可按品牌与机型单独升级，所有机型的下限为 CurrentVersion。
func Version(makeName, model string) int32 {
	p := profile{makeName: knownMake(strings.TrimSpace(makeName)), model: strings.ToUpper(strings.TrimSpace(model))}
	return max(CurrentVersion, models[p])
}

// MaxVersion 是此二进制能领取的最高版本。实际写入仍使用当前照片对应的 Version。
func MaxVersion() int32 {
	version := int32(CurrentVersion)
	for _, v := range models {
		version = max(version, v)
	}
	return version
}

// 每个字段独立注册和回退。需要共同校验的坐标、大小、参考画幅由同一个提取器解析。
// 规则只读，启动时装配完成。每次解析仅访问已经解码的快照，无额外文件读取。
type extractor[T any] interface{ Extract(values) *T }
type extractFunc[T any] func(values) *T

func (fn extractFunc[T]) Extract(v values) *T { return fn(v) }

type field[T any] map[profile]extractor[T]

func (f field[T]) read(p profile, tags values) *T {
	keys := [...]profile{p, {p.makeName, p.model, ""}, {makeName: p.makeName}, {}}
	for i, k := range keys {
		if i > 0 && keys[i-1] == k {
			continue
		}
		if rule := f[k]; rule != nil {
			if v := rule.Extract(tags); v != nil {
				return v
			}
		}
	}
	return nil
}

// 证据与值绑定在同一提取器，替换某机型的来源时不会拼上其他机型的标签名。
type sourced[T any] struct {
	value  T
	source string
}

func fromTag[T any](key string, read func(string) *T) extractFunc[sourced[T]] {
	return func(t values) *sourced[T] {
		if raw := t[key]; raw != "" {
			if v := read(raw); v != nil {
				return &sourced[T]{*v, key}
			}
		}
		return nil
	}
}

type labels map[string]string

func (m labels) keep(s string) string {
	s = strings.ToLower(s)
	if _, ok := m[s]; ok {
		return s
	}
	return ""
}
func (m labels) from(k string) extractFunc[string] {
	return func(t values) *string {
		if v, ok := m[t[k]]; ok {
			return &v
		}
		return nil
	}
}

var (
	metering = labels{
		"average": "average", "center-weighted average": "center_weighted_average",
		"spot": "spot", "multi-spot": "multi_spot", "multi-segment": "multi_segment", "partial": "partial",
		// 佳能扁平输出中的 Evaluative 对应同一原片标准 EXIF 的 Multi-segment。
		"evaluative": "multi_segment",
	}
	focusResults = labels{"focus": "focus", "out of focus": "out_of_focus"}
	focusModes   = labels{
		"af-a": "af_a", "af-s": "af_s", "af-c": "af_c", "af-f": "af_f", "af": "af", "mf": "mf", "manual": "mf",
		"one-shot af": "one_shot", "ai servo af": "ai_servo", "ai focus af": "ai_focus", "manual focus": "mf",
	}
	afAreas = labels{
		"auto (people)": "auto_people", "auto (animal)": "auto_animal",
		"auto": "auto", "pinpoint": "pinpoint", "single": "single", "wide (s)": "wide_s", "wide (l)": "wide_l",
		"wide (c1/c2)": "wide_custom", "dynamic area (s)": "dynamic_area_s", "dynamic area (m)": "dynamic_area_m",
		"dynamic area (l)": "dynamic_area_l", "3d-tracking": "tracking_3d",
	}
	stabilization = labels{
		"on": "on", "off": "off", "normal": "normal", "sport": "sport", "active": "active",
		"on (continuous)": "continuous", "on (shooting)": "shooting", "on (panning)": "panning",
	}
	pictureProfiles = labels{
		"auto": "auto", "standard": "standard", "neutral": "neutral", "vivid": "vivid", "monochrome": "monochrome",
		"portrait": "portrait", "landscape": "landscape", "flat": "flat", "faithful": "faithful", "fine detail": "fine_detail",
		"rich tone portrait": "rich_tone_portrait", "flat monochrome": "flat_monochrome", "deep tone monochrome": "deep_tone_monochrome",
	}
)

// 一组字段只在得到有效值时写入。单个区域损坏不会连带丢弃曝光、白平衡等独立数据。
var (
	wbField            = field[balance]{{}: extractFunc[balance](readBalance)}
	evField            = field[sourced[float64]]{{}: fromTag("ExifIFD:ExposureCompensation", compensation)}
	meterField         = field[string]{{}: metering.from("ExifIFD:MeteringMode")}
	autoISOField       = field[bool]{nikon: extractFunc[bool](autoISO), sony: extractFunc[bool](sonyAutoISO)}
	stabilizationField = field[string]{
		nikon: stabilization.from("Nikon:VibrationReduction"), canon: stabilization.from("Canon:ImageStabilization"),
		sony: stabilization.from("Sony:ImageStabilization"),
	}
	pictureField = field[string]{
		nikon: pictureProfiles.from("Nikon:PictureControlName"), canon: pictureProfiles.from("Canon:PictureStyle"),
		sony: pictureProfiles.from("Sony:CreativeStyle"),
	}
	focusField = field[string]{
		nikon: focusModes.from("Nikon:FocusMode"), canon: focusModes.from("Canon:FocusMode"), sony: focusModes.from("Sony:FocusMode"),
	}
	areaField = field[string]{
		z5: afAreas.from("Nikon:AFAreaMode"), z6II: afAreas.from("Nikon:AFAreaMode"),
		z5II: afAreas.from("Nikon:AFAreaMode"), sony: extractFunc[string](sonyAreaMode),
		canon: canonAreas.from("Canon:AFAreaMode"),
	}
	acquiredField = field[sourced[bool]]{
		eos7DII:   canon65(canonAcquired),
		z5II:      fromTag("Nikon:FocusResult", func(v string) *bool { return new(v == "focus") }),
		eos200DII: extractFunc[sourced[bool]](canonAcquired), eosM6II: extractFunc[sourced[bool]](canonAcquired),
	}
	stableField     = field[sourced[bool]]{apple: fromTag("Apple:AFStable", func(v string) *bool { return new(v == "1") })}
	confidenceField = field[int32]{apple: extractFunc[int32](func(t values) *int32 {
		if v, e := strconv.ParseInt(t["Apple:AFConfidence"], 10, 32); e == nil && v >= 0 {
			return new(int32(v))
		}
		return nil
	})}
	distanceField = field[float64]{
		{}:    extractFunc[float64](subjectDistance),
		nikon: extractFunc[float64](func(t values) *float64 { return distance(t["Nikon:FocusDistance"]) }),
		sony:  extractFunc[float64](sonyFocusDistance),
	}
	rangeField = field[distanceRange]{
		eos7DII:   canon65(canonRange),
		apple:     extractFunc[distanceRange](focusRange),
		eos200DII: extractFunc[distanceRange](canonRange), eosM6II: extractFunc[distanceRange](canonRange),
	}
	regionField = field[[]Region]{
		z5II: nikonRegions("0402", 13, 23),
		z5:   nikonRegions("0301", 9, 9), z6II: nikonRegions("0301", 9, 9),
		eos7DII: canon65(canonRegions),
		a7IV:    extractFunc[[]Region](sonyRegions), a7V: extractFunc[[]Region](sonyRegions),
		eos200DII: extractFunc[[]Region](canonRegions), eosM6II: extractFunc[[]Region](canonRegions),
	}
	subjectField = field[Region]{{}: extractFunc[Region](subjectRegion)}
)

func compensation(s string) *float64 {
	a, b, fraction := strings.Cut(s, "/")
	x, err := strconv.ParseFloat(a, 64)
	if err != nil {
		return nil
	}
	if fraction {
		denom, e := strconv.ParseFloat(b, 64)
		if e != nil || denom == 0 || math.IsInf(denom, 0) {
			return nil
		}
		x /= denom
	}
	if !(x >= -100 && x <= 100) {
		return nil
	}
	return &x
}

func autoISO(t values) *bool {
	if s := t["Nikon:AutoISO"]; s != "" {
		return new(s == "1")
	}
	// 没有 Auto ISO 标记的 ShootingMode 不能据此判为关闭。
	if t["Nikon:ShootingMode"] == "Auto ISO" {
		return new(true)
	}
	return nil
}

func distance(s string) *float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !(v >= 0 && v <= 9999999999) {
		return nil
	}
	return &v
}

type distanceRange struct{ near, far *float64 }

// 标准 EXIF 的拍摄主体距离只在没有厂商距离时采用。0 和无穷远均无有限读数。
func subjectDistance(t values) *float64 {
	d := distance(t["ExifIFD:SubjectDistance"])
	if d == nil || *d <= 0 || *d >= math.MaxUint32 {
		return nil
	}
	return d
}

func focusRange(t values) *distanceRange {
	p := strings.Fields(t["Apple:FocusDistanceRange"])
	if len(p) == 3 && p[1] == "-" {
		p = []string{p[0], p[2]}
	}
	if len(p) != 2 {
		return nil
	}
	near, far := distance(p[0]), distance(p[1])
	if near == nil || far == nil || *near > *far {
		return nil
	}
	return &distanceRange{near, far}
}

// Parse 验证短期快照后按字段选择提取器。空快照与原片已读但无可用字段不同。
func Parse(snapshot []byte) (Result, error) {
	t, err := decode(snapshot)
	if err != nil {
		return Result{}, err
	}
	p := profile{t["Make"], t["Model"], t["Nikon:AFInfo2Version"]}
	r := Result{
		MeteringMode: meterField.read(p, t),
		AutoISO:      autoISOField.read(p, t), StabilizationMode: stabilizationField.read(p, t), PictureProfile: pictureField.read(p, t),
		FocusMode: focusField.read(p, t), AFAreaMode: areaField.read(p, t),
		AFConfidence: confidenceField.read(p, t), FocusDistanceM: distanceField.read(p, t),
	}
	if ev := evField.read(p, t); ev != nil {
		r.CompensationEV, r.CompensationSource = &ev.value, &ev.source
	}
	if acquired := acquiredField.read(p, t); acquired != nil {
		r.FocusAcquired, r.FocusResultSource = &acquired.value, &acquired.source
	}
	if stable := stableField.read(p, t); stable != nil {
		r.AFStable, r.AFStableSource = &stable.value, &stable.source
	}
	if d := rangeField.read(p, t); d != nil {
		r.FocusNearM = d.near
		r.FocusFarM = d.far
	}
	if wb := wbField.read(p, t); wb != nil {
		wb.apply(&r)
	}
	if af := regionField.read(p, t); af != nil {
		r.Regions = *af
	}
	if s := subjectField.read(p, t); s != nil {
		r.Regions = append(r.Regions, *s)
	}
	return r, nil
}
