package photoedit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// prettyReportJSON 使用原两空格JSON格式；数值负零与JS保持一致，字符串中的-0不受影响。
// value必须先通过业务Schema，不使用map重排字段；HTML和Unicode分隔符保留原字符。
func prettyReportJSON(value any) ([]byte, error) {
	raw, e := domain.FutoJSON(value)
	if e != nil {
		return nil, e
	}
	var canonical bytes.Buffer
	quoted, escaped := false, false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if quoted {
			canonical.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if c == '"' {
			quoted = true
		}
		if c == '-' && i+1 < len(raw) && raw[i+1] == '0' && (i+2 == len(raw) || bytes.ContainsRune([]byte(",]} \t\r\n"), rune(raw[i+2]))) {
			continue
		}
		canonical.WriteByte(c)
	}
	var pretty bytes.Buffer
	if e = json.Indent(&pretty, canonical.Bytes(), "", "  "); e != nil {
		return nil, e
	}
	pretty.WriteByte('\n')
	return pretty.Bytes(), nil
}

// histogramMarkdown 显示原五项统计；name为固定标题，舍入与JS Number.toFixed一致。
func histogramMarkdown(name string, value *histogramDTO) string {
	return "- " + name + " · 暗部 " + fixedDigits(*value.Dark, 1) + "% · 中间调 " + fixedDigits(*value.Middle, 1) + "% · 亮部 " + fixedDigits(*value.Bright, 1) + "% · 近黑 " + fixedDigits(*value.Black, 2) + "% · 近白 " + fixedDigits(*value.White, 2) + "%"
}

// reportMarkdown 对已规范化raw生成原下载格式；保留旧方案缺失regions时不同的说明文字。
func reportMarkdown(raw json.RawMessage) ([]byte, error) {
	var header struct {
		Kind string `json:"kind"`
	}
	if e := json.Unmarshal(raw, &header); e != nil {
		return nil, e
	}
	lines := []string{"# 照片后期建议", ""}
	var original, parent, edited *histogramDTO
	switch header.Kind {
	case "codex":
		var report codexReportDTO
		if e := decodeReportJSON(raw, &report); e != nil {
			return nil, e
		}
		plan := report.Plan
		original = report.Original
		lines = append(lines, "图像来源 "+*report.Source, "", "**"+*plan.Verdict+" · "+svgNumber(*plan.Score)+"/10**", "", *plan.Diagnosis, "", "方向 "+*plan.Style, "", "蒙版 "+*plan.Mask, "曲线 "+*plan.Curve, "能改善 "+*plan.Recoverable, "上限 "+*plan.Limits)
		for _, workflow := range []struct {
			title string
			steps []*stepDTO
		}{{"Lightroom Mobile", plan.Lightroom}, {"Snapseed", plan.Snapseed}, {"Photomator", plan.Photomator}} {
			lines = append(lines, "", "## "+workflow.title)
			for index, step := range workflow.steps {
				lines = append(lines, fmt.Sprintf("%d. **%s** — %s。检查 %s", index+1, *step.Tool, *step.Change, *step.Check))
			}
		}
		explanation := "此版本应用了全局调整。局部蒙版、曲线和修复按手工步骤执行。"
		if plan.Render.Regions != nil {
			explanation = "标注图保留完整画幅，成品应用裁剪、全局调整及标注选区的羽化曝光。曲线和修复按手工步骤执行。"
		}
		render, e := prettyReportJSON(plan.Render)
		if e != nil {
			return nil, e
		}
		lines = append(lines, "", "## 效果图参数", explanation, "", "```json", strings.TrimSuffix(string(render), "\n"), "```")
	case "upload":
		var report uploadReportDTO
		if e := decodeReportJSON(raw, &report); e != nil {
			return nil, e
		}
		original, edited = report.Original, report.Edited
		if e := json.Unmarshal(report.Parent, &parent); e != nil {
			return nil, e
		}
		review := report.Review
		lines = append(lines, "图像来源 "+*report.Source, "", *review.Verdict, "", "## 有所改善")
		for _, text := range review.Improvements {
			lines = append(lines, "- "+*text)
		}
		lines = append(lines, "", "## 仍需调整")
		for _, text := range review.Regressions {
			lines = append(lines, "- "+*text)
		}
		lines = append(lines, "", "## 下一步", *review.Next)
	default:
		return nil, errors.New("invalid photo edit report kind")
	}
	lines = append(lines, "", "## 输入图像亮度", histogramMarkdown("原片输入", original))
	if parent != nil {
		lines = append(lines, histogramMarkdown("父版本", parent))
	}
	if edited != nil {
		lines = append(lines, histogramMarkdown("上传版", edited))
	}
	return []byte(strings.Join(lines, "\n") + "\n"), nil
}

// SaveReport 在ctx下验证report，再写ownerID/id的两个临时文件，按原顺序先发布Markdown再发布JSON。
// 目录必须由当前任务预先建立；失败不删除版本或旧报告，调用者不得把失败版本标ready。
func (s *Files) SaveReport(ctx context.Context, ownerID, id string, report domain.PhotoEditAnalysisReport) error {
	var value any
	switch report.Kind {
	case "codex":
		value = struct {
			Kind     string                    `json:"kind"`
			Source   string                    `json:"source"`
			Original domain.PhotoEditHistogram `json:"original"`
			Plan     json.RawMessage           `json:"plan"`
		}{report.Kind, report.Source, report.Original, report.Plan}
	case "upload":
		value = struct {
			Kind     string                     `json:"kind"`
			Source   string                     `json:"source"`
			Original domain.PhotoEditHistogram  `json:"original"`
			Parent   *domain.PhotoEditHistogram `json:"parent"`
			Edited   domain.PhotoEditHistogram  `json:"edited"`
			Review   json.RawMessage            `json:"review"`
		}{report.Kind, report.Source, report.Original, report.Parent, report.Edited, report.Review}
	default:
		return errors.New("invalid photo edit report kind")
	}
	raw, e := domain.FutoJSON(value)
	if e != nil {
		return e
	}
	raw, e = NormalizeReport(raw)
	if e != nil {
		return e
	}
	markdown, e := reportMarkdown(raw)
	if e != nil {
		return e
	}
	// RawMessage保留已验证字段顺序；不能经map解码后再生成报告。
	document, e := prettyReportJSON(raw)
	if e != nil {
		return e
	}
	if _, e = s.path(ownerID, id, "report.json"); e != nil {
		return e
	}
	root, e := os.OpenRoot(s.Root)
	if e != nil {
		return e
	}
	defer root.Close()
	directory := filepath.Join(ownerID, id)
	for _, entry := range []struct {
		name string
		data []byte
	}{{"report.md", markdown}, {"report.json", document}} {
		if e = ctx.Err(); e != nil {
			return e
		}
		file, openError := root.OpenFile(filepath.Join(directory, entry.name+".tmp"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if openError != nil {
			return openError
		}
		_, writeError := file.Write(entry.data)
		closeError := file.Close()
		if writeError != nil {
			return writeError
		}
		if closeError != nil {
			return closeError
		}
	}
	for _, name := range []string{"report.md", "report.json"} {
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = root.Rename(filepath.Join(directory, name+".tmp"), filepath.Join(directory, name)); e != nil {
			return e
		}
	}
	return nil
}
