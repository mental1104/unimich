package domain

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"unicode/utf8"
)

// backupHEIFInvalid 是内部有界解析的短路信号；公开入口转换为原不支持结构错误，不吞掉其他panic。
type backupHEIFInvalid struct{}

// heifEnsure 统一拒绝不满足condition的未知结构及越界地址。
func heifEnsure(condition bool) {
	if !condition {
		panic(backupHEIFInvalid{})
	}
}

// heifSet 将固定协议字面量集合转为只读查询表，调用者不修改返回表。
func heifSet(values ...string) map[string]bool {
	m := make(map[string]bool, len(values))
	for _, v := range values {
		m[v] = true
	}
	return m
}

// errHEIFMissingConfiguration 只表示完整有界结构中某个 HEVC 条目缺少解码配置；不能生成本体配方。
var errHEIFMissingConfiguration = errors.New("HEIF item has no decoder configuration")

var backupHEIFBrands = heifSet("heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs", "mif1", "msf1", "miaf", "MiHE", "MiPr", "MiHB", "MiHA", "tmap")
var backupHEIFImages = heifSet("hvc1", "grid", "iden", "iovl", "tmap")
var backupHEIFReferences = heifSet("dimg", "thmb", "auxl", "prem", "cdsc")
var backupHEIFProperties = heifSet("hvcC", "ispe", "pixi", "colr", "irot", "imir", "auxC", "clap", "pasp", "rloc", "lsel", "mdcv", "clli")

// heifReader 在data的[pos,end)有界区域读取；所有地址保持原JS安全整数范围。
type heifReader struct {
	data     []byte
	pos, end int
}

// newHEIFReader 返回data中start/end所指的只读游标，边界无效即拒绝。
func newHEIFReader(data []byte, start, end int) *heifReader {
	heifEnsure(start >= 0 && end >= start && end <= len(data))
	return &heifReader{data, start, end}
}

// uint 读取width个大端字节并前移，拒绝超过8字节或JS安全整数的值。
func (r *heifReader) uint(width int) int {
	heifEnsure(width >= 0 && width <= 8 && width <= r.end-r.pos)
	var value uint64
	for i := 0; i < width; i++ {
		value = value<<8 | uint64(r.data[r.pos])
		r.pos++
	}
	heifEnsure(value <= 1<<53-1)
	return int(value)
}

// take 借用width个字节并推进，不复制或修改源文件。
func (r *heifReader) take(width int) []byte {
	heifEnsure(width >= 0 && width <= r.end-r.pos)
	result := r.data[r.pos : r.pos+width]
	r.pos += width
	return result
}

// text 读取NUL终止的UTF-8字符串；缺终止符直接拒绝。
func (r *heifReader) text() string {
	end := bytes.IndexByte(r.data[r.pos:r.end], 0)
	heifEnsure(end >= 0)
	result := string(bytes.ToValidUTF8(r.take(end), []byte(string(utf8.RuneError))))
	r.pos++
	return result
}

// finish 拒绝尚未解释的尾部结构。
func (r *heifReader) finish() { heifEnsure(r.pos == r.end) }

// heifBox 表示完整盒和头后数据区域；所有偏移以整个文件为基准。
type heifBox struct {
	kind             string
	start, data, end int
}

// heifExtent 表示条目的物理范围与逻辑顺序、所在容器。
type heifExtent struct{ start, end, index, container int }

// heifItem 保留条目定义、元数据分类与实际载荷位置。
type heifItem struct {
	id                    int
	kind                  string
	metadata              bool
	unconfigured, primary bool
	info                  []byte
	extents               []heifExtent
}

// heifParser 只接受冻结原版支持的静态HEIC结构，计数器限制全文件复杂度。
type heifParser struct {
	data                                               []byte
	entries, extentCount, nalUnits, referencedEntities int
	missingConfiguration                               bool
}

// boxes 解析[start,end)内完整直接子盒，未知长度或非ASCII类型立即拒绝。
func (p *heifParser) boxes(start, end int) []heifBox {
	out := []heifBox{}
	r := newHEIFReader(p.data, start, end)
	for r.pos < end {
		p.entries++
		heifEnsure(p.entries <= 4096*4 && r.pos+8 <= end)
		position := r.pos
		short := r.uint(4)
		kind := string(r.take(4))
		for _, c := range []byte(kind) {
			heifEnsure(c >= 32 && c <= 126)
		}
		size := short
		if short == 1 {
			size = r.uint(8)
		} else if short == 0 {
			size = end - position
			heifEnsure(kind == "mdat")
		}
		heifEnsure(size >= r.pos-position && size <= end-position)
		out = append(out, heifBox{kind, position, r.pos, position + size})
		r.pos = position + size
	}
	r.finish()
	return out
}

// full 校验box的版本和标志，返回头后的游标及实际版本/标志；nil集合只接受0。
func (p *heifParser) full(box heifBox, versions, flags []int) (*heifReader, int, int) {
	r := newHEIFReader(p.data, box.data, box.end)
	version, flag := r.uint(1), r.uint(3)
	heifEnsure(heifIntMember(versions, version) && heifIntMember(flags, flag))
	return r, version, flag
}

// heifIntMember 令nil集合仅含0，其他集合执行精确成员检查。
func heifIntMember(values []int, value int) bool {
	if values == nil {
		return value == 0
	}
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

// single 从boxes中选择恰好一个kind，拒绝重复或缺失。
func (p *heifParser) single(boxes []heifBox, kind string) heifBox {
	var result heifBox
	count := 0
	for _, b := range boxes {
		if b.kind == kind {
			result = b
			count++
		}
	}
	heifEnsure(count == 1)
	return result
}

// optional 从boxes选出至多一个kind；不存在时返回nil。
func (p *heifParser) optional(boxes []heifBox, kind string) *heifBox {
	var result *heifBox
	for _, b := range boxes {
		if b.kind == kind {
			heifEnsure(result == nil)
			copy := b
			result = &copy
		}
	}
	return result
}

// raw 返回box全部原始字节摘要，连同类型/长度共同保护结构。
func (p *heifParser) raw(box heifBox) string { return backupImageHash(p.data[box.start:box.end]) }

// ftyp 校验box中的每个品牌，原始品牌顺序仍参与最终摘要。
func (p *heifParser) ftyp(box heifBox) {
	r := newHEIFReader(p.data, box.data, box.end)
	heifEnsure(box.end-box.data >= 8 && (box.end-box.data)%4 == 0)
	heifEnsure(backupHEIFBrands[string(r.take(4))])
	r.uint(4)
	for r.pos < r.end {
		heifEnsure(backupHEIFBrands[string(r.take(4))])
	}
}

// handler 只接受box中的静态pict处理器及已知保留字段；名称后的额外字节必须全零。
// 整个 hdlr 仍进入结构摘要，允许零填充不意味着忽略处理器或解码属性变化。
func (p *heifParser) handler(box heifBox) {
	r, _, _ := p.full(box, nil, nil)
	heifEnsure(r.uint(4) == 0 && string(r.take(4)) == "pict")
	for _, v := range r.take(12) {
		heifEnsure(v == 0)
	}
	if r.pos < r.end {
		r.text()
		// 真实 HEIC 可在终止符之后再保留零填充；非零尾部仍拒绝，不能跳过未知字段。
		for _, value := range r.take(r.end - r.pos) {
			heifEnsure(value == 0)
		}
		r.finish()
	}
}

// dataInformation 只接受当前box中的单一内部URL，拒绝外部文件引用。
func (p *heifParser) dataInformation(box heifBox) {
	d := p.single(p.boxes(box.data, box.end), "dref")
	heifEnsure(d.start == box.data && d.end == box.end)
	r, _, _ := p.full(d, nil, nil)
	heifEnsure(r.uint(4) == 1)
	u := p.single(p.boxes(r.pos, r.end), "url ")
	heifEnsure(u.start == r.pos && u.end == r.end)
	r, _, _ = p.full(u, nil, []int{1})
	r.finish()
}

// items 从box解析唯一ID、图像/Exif/XMP定义，返回可填充内部范围的条目表。
func (p *heifParser) items(box heifBox) map[int]*heifItem {
	r, v, _ := p.full(box, []int{0, 1}, nil)
	width := 4
	if v == 0 {
		width = 2
	}
	count := r.uint(width)
	heifEnsure(count > 0 && count <= 4096)
	items := map[int]*heifItem{}
	hasHEVC := false
	for _, entry := range p.boxes(r.pos, r.end) {
		heifEnsure(entry.kind == "infe")
		c, v, _ := p.full(entry, []int{2, 3}, []int{0, 1})
		width = 4
		if v == 2 {
			width = 2
		}
		id := c.uint(width)
		heifEnsure(id > 0 && items[id] == nil && c.uint(2) == 0)
		kind := string(c.take(4))
		c.text()
		metadata := kind == "Exif"
		if kind == "mime" {
			metadata = c.text() == "application/rdf+xml"
			heifEnsure(metadata)
			if c.pos < c.end {
				heifEnsure(c.text() == "")
			}
		} else if kind == "uri " {
			// URI 类型只描述该内部条目的载荷；不访问网络，也不把未知载荷当可剥离元数据。
			// 原始 infe、内部 extent 和引用仍参与结构指纹，URI 内容变化必须产生不同身份。
			heifEnsure(c.text() != "")
		} else {
			heifEnsure(metadata || backupHEIFImages[kind])
		}
		c.finish()
		items[id] = &heifItem{id: id, kind: kind, metadata: metadata, info: p.data[entry.start:entry.end], extents: []heifExtent{}}
		hasHEVC = hasHEVC || kind == "hvc1"
	}
	heifEnsure(len(items) == count && hasHEVC)
	return items
}

// locations 将box地址表绑定到items及media/idat内部位置，拒绝外部引用、重叠容器或不安全地址。
func (p *heifParser) locations(box heifBox, items map[int]*heifItem, media []heifBox, idat *heifBox) {
	r, v, _ := p.full(box, []int{0, 1, 2}, nil)
	widths := r.uint(2)
	ow, lw, bw := widths>>12, (widths>>8)&15, (widths>>4)&15
	iw := 0
	if v > 0 {
		iw = widths & 15
	} else {
		heifEnsure(widths&15 == 0)
	}
	heifEnsure(ow <= 8 && lw <= 8 && bw <= 8 && iw <= 8)
	width := 2
	if v == 2 {
		width = 4
	}
	count := r.uint(width)
	heifEnsure(count <= len(items))
	located := map[int]bool{}
	for i := 0; i < count; i++ {
		id := r.uint(width)
		item := items[id]
		method := 0
		if v > 0 {
			method = r.uint(2)
		}
		heifEnsure(item != nil && !located[id] && method <= 1 && r.uint(2) == 0)
		located[id] = true
		base, extents := r.uint(bw), r.uint(2)
		heifEnsure(extents > 0 && extents <= 4096 && (method != 1 || idat != nil))
		for e := 0; e < extents; e++ {
			p.extentCount++
			heifEnsure(p.extentCount <= 8192)
			if v > 0 {
				heifEnsure(r.uint(iw) == 0)
			}
			offset, length := r.uint(ow), r.uint(lw)
			start := base + offset
			if method == 1 {
				start += idat.data
			}
			end := start + length
			heifEnsure(length > 0 && start <= 1<<53-1 && end <= 1<<53-1)
			var container *heifBox
			if method == 1 {
				container = idat
			} else {
				for _, m := range media {
					if start >= m.data && end <= m.end {
						copy := m
						container = &copy
						break
					}
				}
			}
			heifEnsure(container != nil && start >= container.data && end <= container.end)
			item.extents = append(item.extents, heifExtent{start, end, e, container.start})
		}
	}
	r.finish()
	for id, item := range items {
		if !located[id] {
			// 某些 HEIC 的缺配置子项也没有载荷位置；只允许完整字节退化，
			// 不证明子图像可解码；主图或有配置图像缺位置仍然是结构错误。
			heifEnsure(item.unconfigured && !item.primary)
		}
	}
}

// property 验证box已知解码属性的边界与版本，属性全部原始字节仍参与结构摘要。
func (p *heifParser) property(box heifBox) {
	heifEnsure(backupHEIFProperties[box.kind])
	r := newHEIFReader(p.data, box.data, box.end)
	switch box.kind {
	case "hvcC":
		heifEnsure(r.uint(1) == 1)
		r.take(21)
		arrays := r.uint(1)
		for a := 0; a < arrays; a++ {
			r.uint(1)
			count := r.uint(2)
			heifEnsure(count <= 4096)
			for i := 0; i < count; i++ {
				p.nalUnits++
				heifEnsure(p.nalUnits <= 8192)
				length := r.uint(2)
				heifEnsure(length > 0)
				r.take(length)
			}
		}
		r.finish()
	case "ispe":
		r, _, _ = p.full(box, nil, nil)
		heifEnsure(r.uint(4) > 0 && r.uint(4) > 0)
		r.finish()
	case "pixi":
		r, _, _ = p.full(box, nil, nil)
		count := r.uint(1)
		heifEnsure(count > 0 && count <= 16)
		for _, bits := range r.take(count) {
			heifEnsure(bits > 0)
		}
		r.finish()
	case "irot":
		heifEnsure(r.uint(1) <= 3)
		r.finish()
	case "imir":
		heifEnsure(r.uint(1) <= 1)
		r.finish()
	case "auxC":
		r, _, _ = p.full(box, nil, nil)
		heifEnsure(r.text() != "")
	case "colr":
		kind := string(r.take(4))
		heifEnsure(kind == "nclx" || kind == "rICC" || kind == "prof")
		if kind == "nclx" {
			r.take(6)
			heifEnsure(r.uint(1)&127 == 0)
			r.finish()
		} else {
			heifEnsure(r.end-r.pos >= 128)
		}
	case "clap":
		heifEnsure(r.end-r.pos == 32)
	case "pasp":
		heifEnsure(r.uint(4) > 0 && r.uint(4) > 0)
		r.finish()
	case "rloc":
		r, _, _ = p.full(box, nil, nil)
		r.take(8)
		r.finish()
	case "lsel":
		r.take(2)
		r.finish()
	case "mdcv":
		r.take(24)
		r.finish()
	case "clli":
		r.take(4)
		r.finish()
	}
}

// properties 校验box属性容器及items关联，任何重复索引/未知属性均拒绝。
func (p *heifParser) properties(box heifBox, items map[int]*heifItem) {
	children := p.boxes(box.data, box.end)
	for _, c := range children {
		heifEnsure(c.kind == "ipco" || c.kind == "ipma")
	}
	ipco := p.single(children, "ipco")
	properties := p.boxes(ipco.data, ipco.end)
	heifEnsure(len(properties) > 0 && len(properties) <= 4096)
	for _, property := range properties {
		p.property(property)
	}
	associated := map[int]bool{}
	for _, ipma := range children {
		if ipma.kind != "ipma" {
			continue
		}
		r, v, flags := p.full(ipma, []int{0, 1}, []int{0, 1})
		count := r.uint(4)
		heifEnsure(count <= len(items))
		width := 2
		if v != 0 {
			width = 4
		}
		for i := 0; i < count; i++ {
			id := r.uint(width)
			item := items[id]
			heifEnsure(item != nil && !associated[id])
			associated[id] = true
			associations := r.uint(1)
			indexes := map[int]bool{}
			configs := 0
			for a := 0; a < associations; a++ {
				w, mask := 1, 0x7f
				if flags&1 != 0 {
					w, mask = 2, 0x7fff
				}
				value := r.uint(w)
				property := value & mask
				heifEnsure(property <= len(properties) && !indexes[property])
				indexes[property] = true
				if property == 0 {
					heifEnsure(value == 0)
					continue
				}
				if properties[property-1].kind == "hvcC" {
					configs++
				}
			}
			if item.kind == "hvc1" {
				heifEnsure(configs <= 1)
				// 缺配置只允许最终退化为整文件；仍继续检查引用、载荷范围和未知结构。
				item.unconfigured = configs == 0
				p.missingConfiguration = p.missingConfiguration || item.unconfigured
			}
		}
		r.finish()
	}
	for id, item := range items {
		if item.kind == "hvc1" {
			heifEnsure(associated[id])
		}
	}
}

// references 验证box内items引用，仅排除已证明Exif/XMP到图像的cdsc，其余关系按顺序保留摘要。
func (p *heifParser) references(box *heifBox, items map[int]*heifItem) []string {
	result := []string{}
	if box == nil {
		return result
	}
	r, v, _ := p.full(*box, []int{0, 1}, nil)
	width := 2
	if v != 0 {
		width = 4
	}
	for _, entry := range p.boxes(r.pos, r.end) {
		heifEnsure(backupHEIFReferences[entry.kind])
		c := newHEIFReader(p.data, entry.data, entry.end)
		from := items[c.uint(width)]
		count := c.uint(2)
		heifEnsure(from != nil && count > 0 && count <= 4096)
		for i := 0; i < count; i++ {
			p.referencedEntities++
			heifEnsure(p.referencedEntities <= 4096*8)
			item := items[c.uint(width)]
			heifEnsure(item != nil && !item.metadata)
		}
		c.finish()
		if from.metadata {
			heifEnsure(entry.kind == "cdsc")
			continue
		}
		result = append(result, strconv.Itoa(v)+":"+p.raw(entry))
	}
	return result
}

// groups 只接受box内的altr替代组，组ID和图像实体必须唯一且已在items声明。
func (p *heifParser) groups(box heifBox, items map[int]*heifItem) {
	ids := map[int]bool{}
	for _, group := range p.boxes(box.data, box.end) {
		heifEnsure(group.kind == "altr")
		r, _, _ := p.full(group, nil, nil)
		id, count := r.uint(4), r.uint(4)
		heifEnsure(!ids[id] && count > 0 && count <= len(items))
		ids[id] = true
		entities := map[int]bool{}
		for i := 0; i < count; i++ {
			p.referencedEntities++
			heifEnsure(p.referencedEntities <= 4096*8)
			item := items[r.uint(4)]
			heifEnsure(item != nil && !item.metadata && !entities[item.id])
			entities[item.id] = true
		}
		r.finish()
	}
}

// heifRange 将物理范围绑定其声明条目，用于重叠验证和顺序分段。
type heifRange struct {
	heifExtent
	item *heifItem
}

// heifDescriptor 保留原JSON字段顺序，保证结构摘要与冻结TS JSON.stringify字节一致。
type heifDescriptor struct {
	Top        []string              `json:"top"`
	Boxes      []string              `json:"boxes"`
	Items      []heifDescriptorItem  `json:"items"`
	Physical   []heifDescriptorRange `json:"physical"`
	References []string              `json:"references"`
	Gaps       []string              `json:"gaps"`
}

// heifDescriptorItem 保护条目定义和逻辑长度，元数据地址变化不进入摘要。
type heifDescriptorItem struct {
	ID         int    `json:"id"`
	Type       string `json:"type"`
	Definition string `json:"definition"`
	Lengths    []int  `json:"lengths"`
}

// heifDescriptorRange 保护每段图像载荷的条目归属、顺序、长度及原始字节。
type heifDescriptorRange struct {
	ID     int    `json:"id"`
	Index  int    `json:"index"`
	Length int    `json:"length"`
	Bytes  string `json:"bytes"`
}

// inspect 校验完整文件，返回覆盖全部字节的片段与严格解码摘要；未知结构采用统一拒绝。
func (p *heifParser) inspect() ([]backupImagePiece, string) {
	heifEnsure(len(p.data) <= backupImageLimit && isBackupHEIF(p.data))
	top := p.boxes(0, len(p.data))
	for _, b := range top {
		heifEnsure(heifSet("ftyp", "meta", "mdat", "free", "skip")[b.kind])
	}
	ftyp := p.single(top, "ftyp")
	heifEnsure(ftyp.start == 0)
	p.ftyp(ftyp)
	meta := p.single(top, "meta")
	r, _, _ := p.full(meta, nil, nil)
	children := p.boxes(r.pos, r.end)
	allowed := heifSet("hdlr", "dinf", "pitm", "iinf", "iloc", "iref", "iprp", "idat", "grpl", "free", "skip")
	for _, b := range children {
		heifEnsure(allowed[b.kind])
	}
	dinf, iref, idat, grpl := p.optional(children, "dinf"), p.optional(children, "iref"), p.optional(children, "idat"), p.optional(children, "grpl")
	p.handler(p.single(children, "hdlr"))
	items := p.items(p.single(children, "iinf"))
	pitm, v, _ := p.full(p.single(children, "pitm"), []int{0, 1}, nil)
	width := 2
	if v != 0 {
		width = 4
	}
	primary := items[pitm.uint(width)]
	heifEnsure(primary != nil && !primary.metadata && backupHEIFImages[primary.kind])
	primary.primary = true
	pitm.finish()
	if dinf != nil {
		p.dataInformation(*dinf)
	}
	if grpl != nil {
		p.groups(*grpl, items)
	}
	p.properties(p.single(children, "iprp"), items)
	references := p.references(iref, items)
	media := []heifBox{}
	for _, b := range top {
		if b.kind == "mdat" {
			media = append(media, b)
		}
	}
	p.locations(p.single(children, "iloc"), items, media, idat)
	ranges := []heifRange{}
	for _, item := range items {
		for _, extent := range item.extents {
			ranges = append(ranges, heifRange{extent, item})
		}
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].start < ranges[j].start })
	gaps := []string{}
	containers := append([]heifBox{}, media...)
	if idat != nil {
		containers = append(containers, *idat)
	}
	for _, container := range containers {
		cursor := container.data
		for _, extent := range ranges {
			if extent.container != container.start {
				continue
			}
			heifEnsure(extent.start >= cursor)
			if extent.start > cursor {
				gaps = append(gaps, backupImageHash(p.data[cursor:extent.start]))
			}
			cursor = extent.end
		}
		if cursor < container.end {
			gaps = append(gaps, backupImageHash(p.data[cursor:container.end]))
		}
	}
	pieces := []backupImagePiece{}
	cursor := 0
	descriptor := heifDescriptor{Top: []string{}, Boxes: []string{}, Items: []heifDescriptorItem{}, Physical: []heifDescriptorRange{}, References: references, Gaps: gaps}
	for _, extent := range ranges {
		if extent.item.metadata {
			continue
		}
		if extent.start > cursor {
			pieces = append(pieces, backupImagePiece{p.data[cursor:extent.start], true})
		}
		pieces = append(pieces, backupImagePiece{p.data[extent.start:extent.end], false})
		cursor = extent.end
		descriptor.Physical = append(descriptor.Physical, heifDescriptorRange{extent.item.id, extent.index, extent.end - extent.start, backupImageHash(p.data[extent.start:extent.end])})
	}
	heifEnsure(len(descriptor.Physical) > 0)
	if cursor < len(p.data) {
		pieces = append(pieces, backupImagePiece{p.data[cursor:], true})
	}
	for _, b := range top {
		if b.kind != "meta" && b.kind != "mdat" {
			descriptor.Top = append(descriptor.Top, p.raw(b))
		}
	}
	for _, b := range children {
		if b.kind != "iinf" && b.kind != "iloc" && b.kind != "iref" && b.kind != "idat" {
			descriptor.Boxes = append(descriptor.Boxes, p.raw(b))
		}
	}
	ids := []int{}
	for id, item := range items {
		if !item.metadata {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	for _, id := range ids {
		item := items[id]
		lengths := []int{}
		for _, extent := range item.extents {
			lengths = append(lengths, extent.end-extent.start)
		}
		descriptor.Items = append(descriptor.Items, heifDescriptorItem{id, item.kind, backupImageHash(item.info), lengths})
	}
	encoded, err := json.Marshal(descriptor)
	heifEnsure(err == nil)
	return pieces, backupImageHash(encoded)
}

// isBackupHEIF 仅识别完整ftyp内HEIF品牌；识别不代表结构受支持，AVIF明确不匹配。
func isBackupHEIF(data []byte) bool {
	if len(data) < 16 || string(data[4:8]) != "ftyp" {
		return false
	}
	short := binary.BigEndian.Uint32(data)
	start := 8
	size := uint64(short)
	if short == 1 {
		start = 16
		if len(data) < 24 {
			return false
		}
		size = binary.BigEndian.Uint64(data[8:])
	}
	if size < uint64(start+8) || size > uint64(len(data)) || size > uint64(start+8+64*4) || (int(size)-start)%4 != 0 {
		return false
	}
	brands := []string{string(data[start : start+4])}
	for i := start + 8; i < int(size); i += 4 {
		brands = append(brands, string(data[i:i+4]))
	}
	found := false
	for _, b := range brands {
		if b == "avif" || b == "avis" {
			return false
		}
		found = found || backupHEIFBrands[b]
	}
	return found
}

// inspectBackupHEIF 将source严格解析为原格式片段，格式拒绝转换为原图像工具的统一错误。
func inspectBackupHEIF(source []byte) (pieces []backupImagePiece, fingerprint string, err error) {
	defer func() {
		if failure := recover(); failure != nil {
			if _, ok := failure.(backupHEIFInvalid); !ok {
				panic(failure)
			}
			pieces = nil
			fingerprint = ""
			err = errors.New("Unsupported backup reference image")
		}
	}()
	parser := &heifParser{data: source}
	returnPieces, hash := parser.inspect()
	if parser.missingConfiguration {
		return nil, "", errHEIFMissingConfiguration
	}
	return returnPieces, hash, nil
}
