package photoedit

import (
	"context"
	"embed"
	"encoding/json"
	"errors"

	"github.com/mental1104/immich/server/go-api/internal/adapters/photocodex"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// modelData 是冻结原服务的提示词和Zod生成Schema；运行时不依赖Node或执行TypeScript。
//
//go:embed modeldata/*
var modelData embed.FS

// Model 借用API拥有的Analyzer；关闭和后台排队由应用生命周期统一负责。
type Model struct{ Analyzer *photocodex.Analyzer }

// normalizePlan 校验实时方案而非旧报告；新方案必须显式提供regions列表，并剔除全部未知字段。
func normalizePlan(raw json.RawMessage) (json.RawMessage, error) {
	var value *planDTO
	if decodeReportJSON(raw, &value) != nil || !planValid(value) || value.Render.Regions == nil {
		return nil, errors.New("invalid photo edit plan")
	}
	return reportJSON(value)
}

// normalizeReview 校验实时上传评价；空列表有效，null和缺失字段无效。
func normalizeReview(raw json.RawMessage) (json.RawMessage, error) {
	var value *reviewDTO
	if decodeReportJSON(raw, &value) != nil || !reviewValid(value) {
		return nil, errors.New("invalid photo edit review")
	}
	return reportJSON(value)
}

// Plan 在ctx下使用原提示词和严格输出Schema；摘要只来自Analyzer公开通知，不能写入原片。
func (m *Model) Plan(ctx context.Context, input domain.PhotoEditAnalysisInput, summary func(string)) (domain.PhotoEditPlanResult, error) {
	prompt, e := modelData.ReadFile("modeldata/plan-prompt.txt")
	if e != nil {
		return domain.PhotoEditPlanResult{}, e
	}
	schema, e := modelData.ReadFile("modeldata/plan-schema.json")
	if e != nil {
		return domain.PhotoEditPlanResult{}, e
	}
	details := struct {
		Source    string                    `json:"source"`
		Histogram domain.PhotoEditHistogram `json:"histogram"`
		Direction string                    `json:"requestedDirection,omitempty"`
	}{input.Source, input.Original, input.Direction}
	data, e := domain.FutoJSON(details)
	if e != nil {
		return domain.PhotoEditPlanResult{}, e
	}
	text := string(prompt)
	if input.Direction != "" {
		text += "\n结合所给的后期方向。先核对图像证据，只在原片有条件且渲染器支持时应用建议。"
	}
	raw, e := m.Analyzer.Analyze(ctx, photocodex.AnalysisRequest{Prompt: text, Images: input.Paths, Context: data, Schema: photocodex.ResultSchema{JSON: schema, Normalize: normalizePlan}}, summary)
	if e != nil {
		return domain.PhotoEditPlanResult{}, e
	}
	var result struct {
		Render domain.PhotoEditRender `json:"render"`
	}
	if e = json.Unmarshal(raw, &result); e != nil {
		return domain.PhotoEditPlanResult{}, e
	}
	return domain.PhotoEditPlanResult{JSON: raw, Render: result.Render}, nil
}

// Review 在ctx下按原片/当前上传/可选父版顺序调用原评价Schema；nil父版和编辑器保持显式null。
func (m *Model) Review(ctx context.Context, input domain.PhotoEditAnalysisInput, summary func(string)) (json.RawMessage, error) {
	prompt, e := modelData.ReadFile("modeldata/review-prompt.txt")
	if e != nil {
		return nil, e
	}
	schema, e := modelData.ReadFile("modeldata/review-schema.json")
	if e != nil {
		return nil, e
	}
	details := struct {
		Source   string                     `json:"source"`
		Original domain.PhotoEditHistogram  `json:"original"`
		Parent   *domain.PhotoEditHistogram `json:"parent"`
		Edited   domain.PhotoEditHistogram  `json:"edited"`
		Editor   *string                    `json:"editor"`
		Note     string                     `json:"note"`
	}{input.Source, input.Original, input.Parent, input.Edited, input.Editor, input.Note}
	data, e := domain.FutoJSON(details)
	if e != nil {
		return nil, e
	}
	return m.Analyzer.Analyze(ctx, photocodex.AnalysisRequest{Prompt: string(prompt), Images: input.Paths, Context: data, Schema: photocodex.ResultSchema{JSON: schema, Normalize: normalizeReview}}, summary)
}

var _ ports.PhotoEditModel = (*Model)(nil)
