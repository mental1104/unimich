package storage

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
	"github.com/mental1104/immich/server/internal/ports"
)

// workerStorageHandlebars 是冻结的原 MIT Handlebars 4.7.10 原文，来源与摘要见相邻 runtime/notices。
//
//go:embed worker_storage_template_handlebars.js
var workerStorageHandlebars string

// WorkerStorageTemplateRenderer 仅在受锁保护的 VM 中执行原第三方模板库；日期/文件/SQL 均由 Go 处理。
type WorkerStorageTemplateRenderer struct {
	mu          sync.Mutex
	vm          *goja.Runtime
	template    goja.Callable
	raw         string
	initialized bool
}

// NewWorkerStorageTemplateRenderer 加载冻结库，不执行任何业务 JS 或访问外部资源。
func NewWorkerStorageTemplateRenderer() (*WorkerStorageTemplateRenderer, error) {
	vm := goja.New()
	if _, err := vm.RunString(workerStorageHandlebars); err != nil {
		return nil, err
	}
	return &WorkerStorageTemplateRenderer{vm: vm}, nil
}

// ConfigureWorkerStorageTemplate 在 ctx 下复用相同原模板，保留原 compile 的延迟语法检查语义。
func (r *WorkerStorageTemplateRenderer) ConfigureWorkerStorageTemplate(ctx context.Context, raw string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.initialized && r.raw == raw {
		return nil
	}
	hb := r.vm.Get("Handlebars").ToObject(r.vm)
	compile, ok := goja.AssertFunction(hb.Get("compile"))
	if !ok {
		return errors.New("Handlebars compile unavailable")
	}
	options := r.vm.NewObject()
	_ = options.Set("strict", true)
	v, err := compile(hb, r.vm.ToValue(raw), options)
	if err != nil {
		return err
	}
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return errors.New("invalid compiled storage template")
	}
	r.template = fn
	r.raw = raw
	r.initialized = true
	return nil
}

// WorkerStorageTemplateNeedsAlbum 返回原字符串 includes 标志，不解析模板来优化掉原查询。
func (r *WorkerStorageTemplateRenderer) WorkerStorageTemplateNeedsAlbum() (bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Contains(r.raw, "album"), strings.Contains(r.raw, "album-startDate") || strings.Contains(r.raw, "album-endDate")
}

// workerStorageTemplateSanitize 复现原 sanitize-filename 默认删除、Windows 保留名及 UTF-8 255 字节截断。
func workerStorageTemplateSanitize(value string) string {
	value = strings.Map(func(c rune) rune {
		if c < 32 || (c >= 128 && c <= 159) || strings.ContainsRune(`/ ?<>\:*|"`, c) && c != ' ' {
			return -1
		}
		return c
	}, value)
	if strings.Trim(value, ".") == "" || workerStorageReserved.MatchString(value) {
		return ""
	}
	value = strings.TrimRight(value, " .")
	if len(value) <= 255 {
		return value
	}
	value = value[:255]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value
}

var workerStorageReserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)
var workerStorageSlashes = regexp.MustCompile(`/+`)
var workerStorageDots = regexp.MustCompile(`\.+`)
var workerStorageDateTokens = []string{"s", "ss", "SSS", "m", "mm", "d", "dd", "W", "WW", "h", "hh", "H", "HH", "y", "yy", "M", "MM", "MMM", "MMMM"}

// workerStorageDate 按服务器本地时区格式化原 Luxon token，EXIF timeZone 不参与此路径。
func workerStorageDate(value time.Time, token string) string {
	value = value.In(time.Local)
	_, week := value.ISOWeek()
	hour := value.Hour() % 12
	if hour == 0 {
		hour = 12
	}
	switch token {
	case "s":
		return fmt.Sprint(value.Second())
	case "ss":
		return fmt.Sprintf("%02d", value.Second())
	case "SSS":
		return fmt.Sprintf("%03d", value.Nanosecond()/1000000)
	case "m":
		return fmt.Sprint(value.Minute())
	case "mm":
		return fmt.Sprintf("%02d", value.Minute())
	case "d":
		return fmt.Sprint(value.Day())
	case "dd":
		return fmt.Sprintf("%02d", value.Day())
	case "W":
		return fmt.Sprint(week)
	case "WW":
		return fmt.Sprintf("%02d", week)
	case "h":
		return fmt.Sprint(hour)
	case "hh":
		return fmt.Sprintf("%02d", hour)
	case "H":
		return fmt.Sprint(value.Hour())
	case "HH":
		return fmt.Sprintf("%02d", value.Hour())
	case "y":
		return fmt.Sprint(value.Year())
	case "yy":
		return fmt.Sprintf("%02d", value.Year()%100)
	case "M":
		return fmt.Sprint(int(value.Month()))
	case "MM":
		return fmt.Sprintf("%02d", value.Month())
	case "MMM":
		return value.Month().String()[:3]
	case "MMMM":
		return value.Month().String()
	}
	return ""
}

// RenderWorkerStorageTemplate 按原对象插入顺序建立全部 token，严格缺失变量、内置 helper 和 HTML 转义由原库实现。
func (r *WorkerStorageTemplateRenderer) RenderWorkerStorageTemplate(ctx context.Context, in ports.WorkerStorageTemplateRenderInput) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !r.initialized {
		return "", errors.New("Template not initialized")
	}
	object := r.vm.NewObject()
	kind, full := "VID", "VIDEO"
	if in.Asset.Type == "IMAGE" {
		kind, full = "IMG", "IMAGE"
	}
	short := in.Asset.ID
	if len(short) > 12 {
		short = short[len(short)-12:]
	}
	album := ""
	hasAlbum := in.AlbumName != nil && *in.AlbumName != ""
	if hasAlbum {
		album = workerStorageTemplateSanitize(workerStorageDots.ReplaceAllString(*in.AlbumName, ""))
	}
	for _, p := range [][2]string{{"filename", workerStorageTemplateSanitize(in.Filename)}, {"ext", in.Extension}, {"filetype", kind}, {"filetypefull", full}, {"assetId", in.Asset.ID}, {"assetIdShort", short}, {"album", album}, {"make", workerStorageTemplateString(in.Asset.Make)}, {"model", workerStorageTemplateString(in.Asset.Model)}, {"lensModel", workerStorageTemplateString(in.Asset.LensModel)}} {
		_ = object.Set(p[0], p[1])
	}
	for _, token := range workerStorageDateTokens {
		_ = object.Set(token, workerStorageDate(in.Asset.FileCreatedAt, token))
		if hasAlbum {
			for _, v := range []struct {
				key  string
				date *time.Time
			}{{"album-startDate-", in.AlbumStartDate}, {"album-endDate-", in.AlbumEndDate}} {
				text := ""
				if v.date != nil {
					text = workerStorageDate(*v.date, token)
				}
				_ = object.Set(v.key+token, text)
			}
		}
	}
	// VM 不可并发使用；退出前等待取消观察器，避免旧请求中断下一次渲染。
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			r.vm.Interrupt(ctx.Err())
		case <-stop:
		}
	}()
	value, err := r.template(goja.Undefined(), object)
	close(stop)
	<-done
	r.vm.ClearInterrupt()
	if err != nil {
		return "", err
	}
	return workerStorageSlashes.ReplaceAllString(value.String(), "/"), nil
}

// workerStorageTemplateString 将可空相机字段按原 ?? ” 处理并清理文件名字符。
func workerStorageTemplateString(v *string) string {
	if v == nil {
		return ""
	}
	return workerStorageTemplateSanitize(*v)
}

// WorkerStorageTemplateFiles 借用原真实文件原语，补上原片 SHA1，不引入子进程或私有原片算法。
type WorkerStorageTemplateFiles struct{ WorkerFileMigrationFiles }

// HashWorkerStorageTemplateFile 在 ctx 下读取 path 的 SHA1，任何读取错误均传播给原迁移异常边界。
func (WorkerStorageTemplateFiles) HashWorkerStorageTemplateFile(ctx context.Context, path string) ([]byte, error) {
	return (WorkerIntegrityFiles{}).HashWorkerIntegrity(ctx, path)
}

// ValidateWorkerStorageTemplate 沿原 ConfigValidate 使用完整示例渲染；临时编译器不替换正在使用的缓存模板。
func (r *WorkerStorageTemplateRenderer) ValidateWorkerStorageTemplate(ctx context.Context, raw string) error {
	candidate, err := NewWorkerStorageTemplateRenderer()
	if err != nil {
		return err
	}
	if err = candidate.ConfigureWorkerStorageTemplate(ctx, raw); err != nil {
		return errors.New("Invalid storage template")
	}
	now := time.Now()
	album, makeName, model, lens := "album", "FUJIFILM", "X-T50", "XF27mm F2.8 R WR"
	_, err = candidate.RenderWorkerStorageTemplate(ctx, ports.WorkerStorageTemplateRenderInput{Asset: ports.WorkerStorageTemplateAsset{ID: "d587e44b-f8c0-4832-9ba3-43268bbf5d4e", Type: "IMAGE", FileCreatedAt: now, Make: &makeName, Model: &model, LensModel: &lens}, Filename: "IMG_123", Extension: "jpg", AlbumName: &album, AlbumStartDate: &now, AlbumEndDate: &now})
	if err != nil {
		return errors.New("Invalid storage template")
	}
	return nil
}
