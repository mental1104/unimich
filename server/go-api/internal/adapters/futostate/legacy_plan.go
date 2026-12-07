package futostate

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// legacyPGConfig 保存原枚举配置及其PG JSON参数，不向日志暴露加密身份。
type legacyPGConfig struct {
	key   string
	value json.RawMessage
}

// legacyPGBackend 保持旧后端ID，只将JSON转换为原pg驱动实际接受的参数文本。
type legacyPGBackend struct {
	id            sql.NullString
	configuration json.RawMessage
}

// legacyPGRepository 保存本地UUID映射及原远端ID，放置字段和保留策略不改名。
type legacyPGRepository struct {
	id        string
	source    legacyRepositoryRow
	retention json.RawMessage
}

// legacyPGSchedule 是导入后计划，ordering只引用实际导入的本地仓库UUID。
type legacyPGSchedule struct {
	id, name, cron, lastRun, lastFinished sql.NullString
	paused                                bool
	ordering                              []string
}

// legacyPGPath 是过滤孤立路径后的明确本地关联。
type legacyPGPath struct {
	repositoryID string
	path         sql.NullString
}

// legacyPGLink 是过滤孤立引用后的仓库/计划关联。
type legacyPGLink struct {
	repositoryID string
	scheduleID   sql.NullString
}

// legacyPGIntegration 保留配置，且必定按原优先级选中既有计划或补建暂停计划。
type legacyPGIntegration struct {
	repositoryID  string
	scheduleID    sql.NullString
	configuration json.RawMessage
}

// legacyPGMetric 保存旧度量和本地仓库映射；数值在绑定时保持JS精度。
type legacyPGMetric struct {
	repositoryID string
	source       legacyMetricRow
}

// legacyPGJob 是所有JSON已解析的原任务历史，PG写入开始后不再处理未验证旧JSON。
type legacyPGJob struct {
	id, repositoryID string
	source           legacyJobRow
	data, outcome    json.RawMessage
	queued           string
}

// legacyImportPlan 包含完整导入批次；准备失败时没有PG写入，执行失败时整体回滚。
type legacyImportPlan struct {
	config       []legacyPGConfig
	backends     []legacyPGBackend
	repositories []legacyPGRepository
	schedules    []legacyPGSchedule
	paths        []legacyPGPath
	links        []legacyPGLink
	integrations []legacyPGIntegration
	metrics      []legacyPGMetric
	jobs         []legacyPGJob
}

// prepareLegacyImport 按原importFrom完整解析data并建立本地ID映射；不访问数据库或改变旧文件。
// 返回的计划必须整体提交；孤立仓库/路径/关联/度量按原规则过滤，任务保留未知repositoryId。
func prepareLegacyImport(data legacyData) (legacyImportPlan, error) {
	var plan legacyImportPlan
	backendIDs := map[sql.NullString]bool{}
	for _, backend := range data.backends {
		backendIDs[backend.id] = true
	}
	repositoryIDs := map[sql.NullString]string{}
	for _, repository := range data.repositories {
		if backendIDs[repository.backendID] {
			repositoryIDs[repository.id] = legacyToID(repository.id)
		}
	}
	scheduleIDs := map[sql.NullString]bool{}
	for _, schedule := range data.schedules {
		scheduleIDs[schedule.id] = true
	}
	for _, config := range data.config {
		raw, include, err := legacyConfigJSON(config)
		if err != nil {
			return plan, err
		}
		if include {
			plan.config = append(plan.config, legacyPGConfig{config.key.String, raw})
		}
	}
	// throttle旧键是独立的两行；quietHours空串/NULL在原JSON中缺省，bytes即使NaN也保留为null。
	for _, config := range data.config {
		if config.key.Valid && config.key.String == "throttle-bytes-per-sec" {
			value := map[string]any{"bytesPerSec": legacyParseInt(config.value)}
			for _, quiet := range data.config {
				if quiet.key.Valid && quiet.key.String == "throttle-quiet-hours" && quiet.value.Valid && quiet.value.String != "" {
					value["quietHours"] = quiet.value.String
					break
				}
			}
			raw, err := legacyJSON(value)
			if err != nil {
				return plan, err
			}
			plan.config = append(plan.config, legacyPGConfig{"throttle", raw})
			break
		}
	}
	for _, backend := range data.backends {
		raw, err := legacyRawJSON(backend.configuration)
		if err != nil {
			return plan, err
		}
		plan.backends = append(plan.backends, legacyPGBackend{backend.id, raw})
	}
	for _, repository := range data.repositories {
		if !backendIDs[repository.backendID] {
			continue
		}
		if id, ok := repositoryIDs[repository.id]; ok {
			raw, err := legacyRawJSON(repository.retention)
			if err != nil {
				return plan, err
			}
			plan.repositories = append(plan.repositories, legacyPGRepository{id, repository, raw})
		}
	}
	for _, path := range data.paths {
		if id, ok := repositoryIDs[path.id]; ok {
			plan.paths = append(plan.paths, legacyPGPath{id, path.path})
		}
	}
	links := []legacyLinkRow{}
	for _, link := range data.links {
		if _, ok := repositoryIDs[link.repository]; ok && scheduleIDs[link.schedule] {
			links = append(links, link)
		}
	}
	schedules := append([]legacyScheduleRow(nil), data.schedules...)
	for _, integration := range data.integrations {
		repositoryID, ok := repositoryIDs[integration.id]
		if !ok {
			continue
		}
		scheduleID := integration.schedule
		if !scheduleID.Valid || !scheduleIDs[scheduleID] {
			found := false
			for _, link := range links {
				if link.repository == integration.id {
					scheduleID = link.schedule
					found = true
					break
				}
			}
			if !found {
				scheduleID = sql.NullString{String: domain.NewFutoUUID(), Valid: true}
				ordering, _ := json.Marshal([]any{nullableLegacyText(integration.id)})
				schedules = append(schedules, legacyScheduleRow{id: scheduleID, name: sql.NullString{String: "Immich Backup", Valid: true}, cron: sql.NullString{String: "0 2 * * *", Valid: true}, paused: sql.NullInt64{Int64: 1, Valid: true}, ordering: sql.NullString{String: string(ordering), Valid: true}})
				links = append(links, legacyLinkRow{integration.id, scheduleID})
			}
		}
		value, err := legacyJSONValue(integration.configuration)
		if err != nil {
			return plan, err
		}
		configuration, err := legacySpread(value)
		if err != nil {
			return plan, err
		}
		if libraries, exists := configuration["libraries"]; exists {
			if text, ok := libraries.(string); ok && text == "all" {
				configuration["libraries"] = []string{"all"}
			}
		}
		raw, err := legacyJSON(configuration)
		if err != nil {
			return plan, err
		}
		plan.integrations = append(plan.integrations, legacyPGIntegration{repositoryID, scheduleID, raw})
	}
	presets := map[string]string{"0 3 * * *": "@daily", "0 3 * * 0": "@weekly", "0 3 1 * *": "@monthly"}
	for _, schedule := range schedules {
		value, err := legacyJSONValue(schedule.ordering)
		if err != nil {
			return plan, err
		}
		array, ok := value.([]any)
		if !ok {
			return plan, errors.New("legacy schedule ordering is not an array")
		}
		ordering := []string{}
		for _, item := range array {
			if key, valid := legacyIDKey(item); valid {
				if id, exists := repositoryIDs[key]; exists {
					ordering = append(ordering, id)
				}
			}
		}
		cron := schedule.cron
		if preset, exists := presets[cron.String]; cron.Valid && exists {
			cron.String = preset
		}
		plan.schedules = append(plan.schedules, legacyPGSchedule{schedule.id, schedule.name, cron, schedule.lastRun, schedule.lastFinished, schedule.paused.Valid && schedule.paused.Int64 == 1, ordering})
	}
	for _, link := range links {
		plan.links = append(plan.links, legacyPGLink{repositoryIDs[link.repository], link.schedule})
	}
	for _, metric := range data.metrics {
		if id, ok := repositoryIDs[metric.id]; ok {
			plan.metrics = append(plan.metrics, legacyPGMetric{id, metric})
		}
	}
	for _, job := range data.jobs {
		repositoryID, ok := repositoryIDs[sql.NullString{String: job.repositoryID, Valid: true}]
		if !ok {
			repositoryID = job.repositoryID
		}
		value, err := legacyJSONValue(job.data)
		if err != nil {
			return plan, err
		}
		object, err := legacySpread(value)
		if err != nil {
			return plan, err
		}
		if legacyTruthy(object["repositoryId"]) {
			object["repositoryId"] = repositoryID
		}
		raw, err := legacyJSON(object)
		if err != nil {
			return plan, err
		}
		outcome, err := legacyRawJSON(job.outcome)
		if err != nil {
			return plan, err
		}
		queued := "1970-01-01T00:00:00.000Z"
		for _, date := range []sql.NullString{job.queued, job.start, job.end} {
			if date.Valid && date.String != "" {
				queued = date.String
				break
			}
		}
		plan.jobs = append(plan.jobs, legacyPGJob{legacyToID(job.id), repositoryID, job, raw, outcome, queued})
	}
	return plan, nil
}

// nullableLegacyText 仅用于生成原JSON排序字段，NULL不能被空串替代；不用于SQL字符串拼接。
func nullableLegacyText(value sql.NullString) any {
	if !value.Valid {
		return nil
	}
	return value.String
}
