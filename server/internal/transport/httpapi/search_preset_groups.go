package httpapi

import (
	"encoding/json"
	"sort"

	"github.com/mental1104/immich/server/internal/domain"
)

func groupCondition(branches []domain.SearchBranch) domain.SearchCondition {
	return domain.SearchCondition{Field: "forkGroups", Operator: "any", Value: domain.SearchValue{Kind: domain.SearchGroups, Groups: branches}}
}

// 每组独立编译时间、位置、目录等条件。文件名候选只在所属组内取并集。
// 禁止嵌套用户分组，权限、可见性、文字排名等条件只能在根部决定。
func compilePresetGroups(raw json.RawMessage) (domain.SearchCondition, error) {
	items, err := presetArray(raw, 1, 64, false)
	if err != nil {
		return domain.SearchCondition{}, err
	}
	branches := make([]domain.SearchBranch, 0, len(items))
	for _, item := range items {
		obj, e := presetObject(item)
		if e != nil || obj["anyOf"] != nil {
			return domain.SearchCondition{}, invalidBody()
		}
		q, e := compilePresetFilter(item, false)
		if e != nil {
			return domain.SearchCondition{}, e
		}
		branch := q.Filter
		if len(q.Or) > 0 {
			branch.Conditions = append(branch.Conditions, groupCondition(q.Or))
		}
		// 保证统一搜索翻页的指纹不受 map 迭代顺序影响。
		sort.SliceStable(branch.Conditions, func(i, j int) bool { return branch.Conditions[i].Field < branch.Conditions[j].Field })
		branches = append(branches, branch)
	}
	return groupCondition(branches), nil
}
