package application

import (
	"context"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// PhotoEditAnalyzer 编排一版真实分析；原片选择、图像处理、模型和报告均通过独立端口，不接收任意文件路径。
type PhotoEditAnalyzer struct {
	Service   *PhotoEdit
	Workspace ports.PhotoEditWorkspace
	Original  ports.PhotoEditOriginal
	Model     ports.PhotoEditModel
}

// AnalyzePhotoEdit 在API拥有的ctx下重新授权actor/row，按原准备→分析→渲染→保存顺序执行。
// progress只在本任务执行期间使用；任何失败保留版本文件，由串行调度器更新failed状态。
func (a *PhotoEditAnalyzer) AnalyzePhotoEdit(ctx context.Context, actor domain.Actor, row domain.PhotoEditVersion, progress func(string, string)) error {
	asset, e := a.Service.source(ctx, actor, row.AssetID)
	if e != nil {
		return e
	}
	source, input, release, e := a.Original.PhotoEditOriginal(ctx, actor, asset)
	if e != nil {
		return e
	}
	e = a.Workspace.SavePreview(ctx, row.OwnerID, row.ID, "original-input.jpg", input)
	release()
	if e != nil {
		return e
	}
	original, e := a.Workspace.ImagePath(ctx, row.OwnerID, row.ID, "original-input.jpg")
	if e != nil {
		return e
	}
	histogram, e := a.Workspace.Measure(ctx, row.OwnerID, row.ID, "original-input.jpg")
	if e != nil {
		return e
	}
	summary := func(delta string) { progress("", delta) }
	modelInput := domain.PhotoEditAnalysisInput{Paths: []string{original}, Source: source, Original: histogram, Direction: row.Note, Editor: row.Editor, Note: row.Note}
	report := domain.PhotoEditAnalysisReport{Kind: row.Kind, Source: source, Original: histogram}
	if row.Kind == "codex" {
		progress("analyzing", "")
		result, e := a.Model.Plan(ctx, modelInput, summary)
		if e != nil {
			return e
		}
		progress("rendering", "")
		if e = a.Workspace.SaveRender(ctx, row.OwnerID, row.ID, result.Render); e != nil {
			return e
		}
		image, e := a.Workspace.ImagePath(ctx, row.OwnerID, row.ID, "image.jpg")
		if e != nil {
			return e
		}
		if e = a.Workspace.SavePreview(ctx, row.OwnerID, row.ID, "preview.jpg", image); e != nil {
			return e
		}
		report.Plan = result.JSON
	} else {
		edited, e := a.Workspace.ImagePath(ctx, row.OwnerID, row.ID, "preview.jpg")
		if e != nil {
			return e
		}
		modelInput.Paths = append(modelInput.Paths, edited)
		if row.ParentID != nil {
			parent, e := a.Service.version(ctx, actor, row.AssetID, *row.ParentID)
			if e != nil {
				return e
			}
			if parent.Kind == "upload" || parent.State == "ready" {
				parentFile, fileError := a.Workspace.ImagePath(ctx, parent.OwnerID, parent.ID, "preview.jpg")
				if fileError == nil {
					measured, e := a.Workspace.Measure(ctx, parent.OwnerID, parent.ID, "preview.jpg")
					if e != nil {
						return e
					}
					modelInput.Parent = &measured
					modelInput.Paths = append(modelInput.Paths, parentFile)
				}
			}
		}
		modelInput.Edited, e = a.Workspace.Measure(ctx, row.OwnerID, row.ID, "preview.jpg")
		if e != nil {
			return e
		}
		progress("analyzing", "")
		review, e := a.Model.Review(ctx, modelInput, summary)
		if e != nil {
			return e
		}
		report.Edited, report.Parent, report.Review = modelInput.Edited, modelInput.Parent, review
	}
	progress("saving", "")
	return a.Workspace.SaveReport(ctx, row.OwnerID, row.ID, report)
}

var _ ports.PhotoEditAnalysis = (*PhotoEditAnalyzer)(nil)
