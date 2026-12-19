package postgres

import (
	"strings"

	"github.com/mental1104/immich/server/internal/domain"
)

// 只把独立后缀视为格式条件。完整文件名、目录和文件名前缀仍可用来找到一组版本。
func formatFilter(field domain.SearchField, op domain.SearchOperator, text string) bool {
	if field != "originalFileName" && field != "originalPath" {
		return false
	}
	switch op {
	case "endsWith", "like", "notLike":
	default:
		return false
	}
	ext := strings.TrimSpace(text)
	if op == "endsWith" && !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return domain.MediaType(ext) != ""
}

// 从允许扩展的分支里去掉格式限定。根和子组是交集，组内是并集，不能让
// “某目录的 DNG 或另一目录的全部照片”把前一目录的 JPG 也带出来。
func expandableBranch(in domain.SearchBranch) (domain.SearchBranch, bool, bool) {
	var out domain.SearchBranch
	changed := false
	for _, c := range in.Conditions {
		if formatFilter(c.Field, c.Operator, c.Value.Text) {
			return domain.SearchBranch{}, false, true
		}
		if c.Field == "forkGroups" {
			groups, pruned := expandableGroups(c.Value.Groups)
			if len(groups) == 0 {
				return domain.SearchBranch{}, false, true
			}
			c.Value.Groups = groups
			changed = changed || pruned
		}
		out.Conditions = append(out.Conditions, c)
	}
	return out, true, changed
}

func expandableGroups(in []domain.SearchBranch) ([]domain.SearchBranch, bool) {
	var out []domain.SearchBranch
	changed := false
	for _, br := range in {
		x, ok, pruned := expandableBranch(br)
		if ok {
			out = append(out, x)
		}
		changed = changed || pruned
	}
	return out, changed
}

// 先按原条件求可见版本组，再让同一所有者、可见范围和媒体类型的成员参与外层排序和分页。
// 非关联子查询复用绑定值。直接命中和同组命中用 OR 去重，不放宽外层授权和临时浏览条件。
func (b *searchSQL) includeVersions(base int, seed string) {
	if len(b.conditions) <= base {
		return
	}
	direct := strings.Join(b.conditions[base:], " AND ")
	if seed == "" {
		seed = direct
	}
	scope := strings.Join(b.conditions[:base], " AND ")
	const eligible = `asset."stackId" IS NOT NULL AND asset."deletedAt" IS NULL AND asset.visibility IN ('timeline','archive')`
	const key = `asset."stackId",asset."ownerId",asset.visibility,asset.type`
	b.conditions = append(b.conditions[:base], `((`+direct+`) OR (`+eligible+` AND (`+key+`) IN (
 SELECT `+key+` FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id
 WHERE `+eligible+` AND `+scope+` AND `+seed+`)))`)
}

func (b *searchSQL) structuredVersions(base int, q domain.StructuredSearch, indexed bool) error {
	top, ok, changed := expandableBranch(q.Filter)
	if !ok {
		return nil
	}
	groups, pruned := expandableGroups(q.Or)
	if len(q.Or) > 0 && len(groups) == 0 {
		return nil
	}
	seed := ""
	if changed || pruned {
		var err error
		seed, err = b.structuredBranch(top)
		if err != nil {
			return err
		}
		var parts []string
		for _, group := range groups {
			part, e := b.structuredBranch(group)
			if e != nil {
				return e
			}
			parts = append(parts, part)
		}
		if len(parts) > 0 {
			seed += " AND (" + strings.Join(parts, " OR ") + ")"
		}
	}
	if indexed && seed == "" {
		b.albumMatches(base)
	} else {
		b.includeVersions(base, seed)
	}
	// 人物排除是查看者的隐私偏好，每个返回版本都必须满足。
	for _, c := range q.Filter.Conditions {
		if c.Field == "personIds" && c.Operator == "none" {
			expr, e := b.structuredCondition(c)
			if e != nil {
				return e
			}
			b.conditions = append(b.conditions, expr)
		}
	}
	return nil
}

// 目录与标签混合时，单个 OR 会使路径索引失效，按时间倒扫大量无关资产。
// 只拆分有正向索引条件的相簿分组，保留组内的文件名、类型等全部条件。
func (b *searchSQL) albumFilter(filter domain.SearchBranch, browse bool) (string, bool, error) {
	if browse {
		for i, c := range filter.Conditions {
			if c.Field != "forkGroups" || c.Operator != "any" || c.Value.Kind != domain.SearchGroups {
				continue
			}
			var paths, tags []domain.SearchBranch
			for _, g := range c.Value.Groups {
				path, tag := false, false
				for _, item := range g.Conditions {
					path = path || item.Field == "originalPath" && item.Operator == "startsWith"
					tag = tag || item.Field == "tagIds" && (item.Operator == "any" || item.Operator == "all")
				}
				switch {
				case path:
					paths = append(paths, g)
				case tag:
					tags = append(tags, g)
				}
			}
			if len(paths) == 0 || len(tags) == 0 || len(paths)+len(tags) != len(c.Value.Groups) {
				continue
			}
			var parts []string
			for _, groups := range [][]domain.SearchBranch{paths, tags} {
				branch := filter
				branch.Conditions = append([]domain.SearchCondition(nil), filter.Conditions...)
				branch.Conditions[i].Value.Groups = groups
				expr, err := b.structuredBranch(branch)
				if err != nil {
					return "", false, err
				}
				parts = append(parts, `SELECT asset.id FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE `+expr)
			}
			return "asset.id IN (" + strings.Join(parts, " UNION ALL ") + ")", true, nil
		}
	}
	expr, err := b.structuredBranch(filter)
	return expr, false, err
}

// 只算一次直接命中集。外层仍逐项执行权限、临时筛选和人物排除，IN 对重叠与版本去重。
func (b *searchSQL) albumMatches(base int) {
	scope := strings.Join(b.conditions[:base], " AND ")
	direct := strings.Join(b.conditions[base:], " AND ")
	b.conditions = append(b.conditions[:base], `asset.id IN (
 WITH hits AS MATERIALIZED (
 SELECT asset.id,asset."stackId",asset."ownerId",asset.visibility,asset.type,asset."deletedAt"
 FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE `+scope+` AND `+direct+`)
 SELECT id FROM hits UNION ALL
 SELECT sibling.id FROM (SELECT DISTINCT "stackId","ownerId",visibility,type FROM hits
 WHERE "stackId" IS NOT NULL AND "deletedAt" IS NULL AND visibility IN ('timeline','archive')) h
 JOIN asset sibling ON sibling."stackId"=h."stackId"
 AND sibling."ownerId"=h."ownerId" AND sibling.visibility=h.visibility AND sibling.type=h.type
 AND sibling."deletedAt" IS NULL)`)
}
