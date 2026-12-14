package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/histogram"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// WorkerAssetThumbnails 迁移普通和编辑两个业务主体；借用资源，不启动队列消费者、不修改原片。
type WorkerAssetThumbnails struct {
	store          ports.WorkerThumbnailAssetStore
	config         ports.WorkerThumbnailImageConfig
	videoConfig    ports.WorkerThumbnailVideoConfig
	renderer       ports.WorkerThumbnailRenderer
	video          ports.WorkerThumbnailVideoRenderer
	paths          ports.WorkerMediaPaths
	folders        ports.WorkerThumbnailFolders
	files          ports.WorkerThumbnailOriginalFiles
	jobs           ports.AssetFileJobs
	processInvalid bool
	// OnHistogram 只在组装时设置。调用方独立提交，不能因统计失败回滚已生成的预览。
	OnHistogram func(context.Context, ports.WorkerThumbnailAssetData, *histogram.Result)
}

// NewWorkerAssetThumbnails 固定依赖与原invalid-images环境值，调用方拥有数据库、工具、队列生命周期。
func NewWorkerAssetThumbnails(store ports.WorkerThumbnailAssetStore, config ports.WorkerThumbnailImageConfig, videoConfig ports.WorkerThumbnailVideoConfig, renderer ports.WorkerThumbnailRenderer, video ports.WorkerThumbnailVideoRenderer, paths ports.WorkerMediaPaths, folders ports.WorkerThumbnailFolders, files ports.WorkerThumbnailOriginalFiles, jobs ports.AssetFileJobs, processInvalid bool) *WorkerAssetThumbnails {
	return &WorkerAssetThumbnails{store: store, config: config, videoConfig: videoConfig, renderer: renderer,
		video: video, paths: paths, folders: folders, files: files, jobs: jobs, processInvalid: processInvalid}
}

// WorkerThumbnailTonemap 只读取原ThumbnailConfig需要的ffmpeg设置，仍通过共享withCache:true读取。
func (s *ServerInfo) WorkerThumbnailTonemap(ctx context.Context) (string, error) {
	value, err := s.WorkerConfiguration(ctx, true)
	if err != nil {
		return "", err
	}
	tonemap, ok := configValue(value, "ffmpeg", "tonemap").(string)
	if !ok {
		return "", errors.New("invalid worker thumbnail tonemap configuration")
	}
	return tonemap, nil
}

// HandleWorkerJob 保留原读取/配置/隐藏检查/备份恢复顺序；编辑没有额外hidden过滤。
func (s *WorkerAssetThumbnails) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (outcome domain.WorkerJobOutcome, err error) {
	edited := job.Name == "AssetEditThumbnailGeneration" && job.Queue == "editor"
	if !edited && (job.Name != "AssetGenerateThumbnails" || job.Queue != "thumbnailGeneration") {
		return "", errors.New("unsupported worker asset thumbnail job")
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	var data struct{ ID string }
	if err = json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	asset, err := s.store.WorkerThumbnailAsset(ctx, data.ID)
	if err != nil {
		return "", err
	}
	image, err := s.config.WorkerThumbnailImagePolicy(ctx)
	if err != nil {
		return "", err
	}
	if asset == nil {
		return domain.WorkerJobFailed, nil
	}
	if !edited && asset.Visibility == "hidden" {
		return domain.WorkerJobSkipped, nil
	}
	if asset.BackupChecksum != nil {
		path, recipe, readErr := s.store.WorkerThumbnailOriginal(ctx, asset.ID)
		if readErr != nil {
			return "", readErr
		}
		if recipe == nil {
			return "", errors.New("Missing backup metadata recovery")
		}
		restored, release, recoverErr := s.files.RecoverWorkerThumbnailOriginal(ctx, path, recipe)
		if recoverErr != nil {
			return "", recoverErr
		}
		defer func() { err = errors.Join(err, release()) }()
		asset.OriginalPath = restored
	} else if originals, ok := s.files.(ports.WorkerContentOriginalFiles); ok {
		resolved, cleanup, cause := originals.ResolveWorkerContentOriginal(ctx, asset.OriginalPath)
		if cause != nil {
			return "", cause
		}
		defer func() { err = errors.Join(err, cleanup()) }()
		asset.OriginalPath = resolved
	}
	if edited {
		return s.edit(ctx, *asset, image)
	}
	if asset.Type == "VIDEO" && asset.Video == nil {
		if probe, ok := s.video.(interface {
			NoMediaStreams(context.Context, string) (bool, error)
		}); ok {
			empty, cause := probe.NoMediaStreams(ctx, asset.OriginalPath)
			if cause != nil {
				return "", cause
			}
			if empty {
				return domain.WorkerJobNoStreams, nil
			}
		}
	}
	return s.generate(ctx, *asset, image)
}

// workerThumbnailGenerated 固定本轮输出登记和像素尺寸，hash由真实像素计算，禁止由文件名伪造。
type workerThumbnailGenerated struct {
	files         []ports.WorkerThumbnailFile
	hash          []byte
	histogram     *histogram.Result
	width, height float64
}

// workerThumbnailDecoded 拥有共享像素与可选内嵌图；close只回收本轮临时文件，最终输出不回收。
type workerThumbnailDecoded struct {
	pixels                         ports.WorkerThumbnailPixels
	extracted                      *ports.WorkerThumbnailExtract
	colorspace                     string
	fullsize, convert, transparent bool
}

// close 等待所有渲染结束后调用，同时回收两个可选资源，保留清理失败。
func (d workerThumbnailDecoded) close() error {
	var first error
	if d.pixels.Release != nil {
		first = d.pixels.Release()
	}
	if d.extracted != nil {
		first = errors.Join(first, d.extracted.Release())
	}
	return first
}

// workerThumbnailWebSupported 保留原浏览器支持后缀集合，JPEG XL仍需要完整衍生图。
func workerThumbnailWebSupported(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".avif", ".bmp", ".gif", ".jfif", ".jpeg", ".jpg", ".png", ".webp":
		return true
	}
	return false
}

// workerThumbnailCanBeTransparent 只在原支持后缀查询metadata.hasAlpha，不按内容推断其他格式。
func workerThumbnailCanBeTransparent(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".avif", ".bmp", ".gif", ".heic", ".heif", ".hif", ".jxl", ".png", ".svg", ".tif", ".tiff", ".webp":
		return true
	}
	return false
}

// workerThumbnailSRGB 复现源EXIF启发式；缺颜色说明且bits缺失默认sRGB，不替换为解码后ICC判断。
func workerThumbnailSRGB(exif ports.WorkerThumbnailExif) bool {
	var color, profile string
	if exif.Colorspace != nil {
		color = *exif.Colorspace
	}
	if exif.ProfileDescription != nil {
		profile = *exif.ProfileDescription
	}
	if color != "" || profile != "" {
		return strings.Contains(strings.ToLower(color), "srgb") || strings.Contains(strings.ToLower(profile), "srgb")
	}
	if exif.BitsPerSample != nil && *exif.BitsPerSample != 0 {
		return *exif.BitsPerSample == 8
	}
	return true
}

// extract 优先使用 NEF 和 ARW 的内嵌画面，失败回收已创建的临时文件。
func (s *WorkerAssetThumbnails) extract(ctx context.Context, asset ports.WorkerThumbnailAssetData, image ports.WorkerThumbnailImagePolicy, edited bool) (decoded workerThumbnailDecoded, err error) {
	defer func() {
		if err != nil {
			err = errors.Join(err, decoded.close())
		}
	}()
	ext := strings.ToLower(filepath.Ext(asset.OriginalFileName))
	// 这两类原片可能无法直接解码。优先取相机内嵌的 JPEG，供预览、全尺寸查看和直方图共用。
	preferEmbedded := ext == ".nef" || ext == ".arw"
	if (image.ExtractEmbedded || preferEmbedded) && workerThumbnailRawFilename(asset.OriginalFileName) {
		decoded.extracted, err = s.renderer.ExtractWorkerThumbnail(ctx, asset.OriginalPath)
		if err != nil {
			return decoded, err
		}
		if decoded.extracted != nil && !preferEmbedded {
			info, inspectErr := s.renderer.InspectWorkerThumbnail(ctx, decoded.extracted.Path)
			if inspectErr != nil {
				return decoded, inspectErr
			}
			if min(info.Width, info.Height) < image.Preview.Size {
				if err = decoded.extracted.Release(); err != nil {
					return decoded, err
				}
				decoded.extracted = nil
			}
		}
	}
	panorama := asset.Exif.ProjectionType != nil && *asset.Exif.ProjectionType == "EQUIRECTANGULAR"
	decoded.fullsize = ((image.FullsizeEnabled || preferEmbedded || panorama) && !workerThumbnailWebSupported(asset.OriginalPath)) || edited
	decoded.convert = decoded.fullsize && (decoded.extracted == nil || !workerThumbnailWebSupported(" ."+decoded.extracted.Format))
	input := asset.OriginalPath
	var orientation *string
	if decoded.extracted != nil {
		input = decoded.extracted.Path
		orientation = asset.Exif.Orientation
	}
	current, configErr := s.config.WorkerThumbnailImagePolicy(ctx)
	if configErr != nil {
		return decoded, configErr
	}
	decoded.colorspace = current.Colorspace
	if workerThumbnailSRGB(asset.Exif) {
		decoded.colorspace = "srgb"
	}
	size := image.Preview.Size
	if decoded.convert {
		size = 0
	}
	options := ports.WorkerThumbnailDecodeOptions{Colorspace: decoded.colorspace, ProcessInvalidImages: s.processInvalid, Orientation: orientation, Size: size}
	if s.OnHistogram != nil && !edited && asset.Type == "IMAGE" && asset.CaptureRevision != "" {
		options.HistogramSource = histogram.Original
		if decoded.extracted != nil {
			options.HistogramSource = histogram.Embedded
		}
	}
	decoded.pixels, err = s.renderer.DecodeWorkerThumbnail(ctx, input, options)
	if err != nil {
		return decoded, err
	}
	if decoded.extracted == nil && workerThumbnailCanBeTransparent(asset.OriginalPath) {
		info, inspectErr := s.renderer.InspectWorkerThumbnail(ctx, asset.OriginalPath)
		if inspectErr != nil {
			return decoded, inspectErr
		}
		decoded.transparent = info.IsTransparent
	}
	return decoded, nil
}

// imageFile 推导原StorageCore固定路径；透明标志沿原图元数据，即使JPEG丢alpha也不改登记语义。
func (s *WorkerAssetThumbnails) imageFile(asset ports.WorkerThumbnailAssetData, kind string, encoding ports.WorkerThumbnailEncoding, edited, transparent bool) ports.WorkerThumbnailFile {
	return ports.WorkerThumbnailFile{AssetID: asset.ID, Type: kind, Path: s.paths.WorkerImagePath(asset.ID, asset.OwnerID, kind, encoding.Format, edited), IsEdited: edited, IsProgressive: encoding.Progressive && encoding.Format == "jpeg", IsTransparent: transparent}
}

// workerThumbnailParallel 运行原Promise.all各个独立图像动作；返回首个实际错误前等待借用像素的全部进程退出。
func workerThumbnailParallel(actions ...func() error) error {
	var wg sync.WaitGroup
	results := make(chan error, len(actions))
	for _, action := range actions {
		wg.Add(1)
		go func() { defer wg.Done(); results <- action() }()
	}
	wg.Wait()
	close(results)
	var first error
	for err := range results {
		if first == nil && err != nil {
			first = err
		}
	}
	return first
}

// renderImage 用一次真实解码完成hash、缩略图、预览及可选fullsize；同一像素源避免RAW重复开发。
func (s *WorkerAssetThumbnails) renderImage(ctx context.Context, asset ports.WorkerThumbnailAssetData, image ports.WorkerThumbnailImagePolicy, edited bool) (generated workerThumbnailGenerated, err error) {
	decoded, err := s.extract(ctx, asset, image, edited)
	if err != nil {
		return generated, err
	}
	defer func() { err = errors.Join(err, decoded.close()) }()
	generated.histogram = decoded.pixels.Histogram
	preview := s.imageFile(asset, "preview", image.Preview, edited, decoded.transparent)
	thumbnail := s.imageFile(asset, "thumbnail", image.Thumbnail, edited, decoded.transparent)
	if err = s.folders.EnsureWorkerFolders(ctx, preview.Path); err != nil {
		return generated, err
	}
	edits := []domain.FaceEdit{}
	if edited {
		edits = asset.Edits
	}
	render := func(file ports.WorkerThumbnailFile, encoding ports.WorkerThumbnailEncoding, tier int) func() error {
		return func() error {
			if encoding.Size > 0 && !edited {
				encoding.Size = boundedThumbnailSize(decoded.pixels.Width, decoded.pixels.Height, encoding.Size)
			}
			_, err := s.renderer.RenderWorkerThumbnail(ctx, decoded.pixels, ports.WorkerThumbnailRenderOptions{Colorspace: decoded.colorspace, Format: encoding.Format, Size: encoding.Size, Quality: encoding.Quality, Progressive: encoding.Progressive, DecodingTier: tier, Edits: edits}, file.Path)
			return err
		}
	}
	actions := []func() error{func() error {
		var err error
		generated.hash, err = s.renderer.HashWorkerThumbnail(ctx, decoded.pixels, edits)
		return err
	}, render(thumbnail, image.Thumbnail, 4), render(preview, image.Preview, 0)}
	generated.files = []ports.WorkerThumbnailFile{preview, thumbnail}
	var fullsize *ports.WorkerThumbnailFile
	if decoded.convert {
		file := s.imageFile(asset, "fullsize", image.Fullsize, edited, decoded.transparent)
		fullsize = &file
		actions = append(actions, render(file, image.Fullsize, 0))
	} else if decoded.fullsize && decoded.extracted != nil && decoded.extracted.Format == "jpeg" {
		encoding := image.Fullsize
		encoding.Format = "jpeg"
		encoding.Progressive = image.Fullsize.Progressive && image.Fullsize.Format == "jpeg"
		file := s.imageFile(asset, "fullsize", encoding, false, decoded.transparent)
		fullsize = &file
		// 原实现先启动三个Promise再复制内嵌JPEG；放入同批实际动作保留部分输出且最终等待全部工具收尾。
		actions = append(actions, func() error {
			if err := s.folders.EnsureWorkerFolders(ctx, file.Path); err != nil {
				return err
			}
			if err := s.files.CopyWorkerThumbnailFile(ctx, decoded.extracted.Path, file.Path); err != nil {
				return err
			}
			_, err := s.renderer.WriteWorkerThumbnailExif(ctx, file.Path, asset.Exif.Orientation, asset.Exif.Colorspace)
			return err
		})
	}
	if err = workerThumbnailParallel(actions...); err != nil {
		return generated, err
	}
	if fullsize != nil {
		generated.files = append(generated.files, *fullsize)
	}
	if asset.Exif.ProjectionType != nil && *asset.Exif.ProjectionType == "EQUIRECTANGULAR" {
		copies := []func() error{func() error {
			_, err := s.renderer.CopyWorkerThumbnailTagGroup(ctx, "XMP-GPano", asset.OriginalPath, preview.Path)
			return err
		}}
		if fullsize != nil {
			copies = append(copies, func() error {
				_, err := s.renderer.CopyWorkerThumbnailTagGroup(ctx, "XMP-GPano", asset.OriginalPath, fullsize.Path)
				return err
			})
		}
		if err = workerThumbnailParallel(copies...); err != nil {
			return generated, err
		}
	}
	generated.width, generated.height = float64(decoded.pixels.Width), float64(decoded.pixels.Height)
	if edited {
		for _, edit := range edits {
			if edit.Action == "crop" {
				generated.width, generated.height = edit.Parameters.Width, edit.Parameters.Height
				break
			}
		}
		for _, edit := range edits {
			if edit.Action == "rotate" && (edit.Parameters.Angle == 90 || edit.Parameters.Angle == 270) {
				generated.width, generated.height = generated.height, generated.width
			}
		}
	}
	return generated, nil
}

// renderVideo 保留原两次顺序ffmpeg与preview解码/hash；JXL仅在视频分支回退WebP。
func (s *WorkerAssetThumbnails) renderVideo(ctx context.Context, asset ports.WorkerThumbnailAssetData, image ports.WorkerThumbnailImagePolicy) (generated workerThumbnailGenerated, err error) {
	previewEncoding, thumbnailEncoding := image.Preview, image.Thumbnail
	if previewEncoding.Format == "jxl" {
		previewEncoding.Format = "webp"
	}
	if thumbnailEncoding.Format == "jxl" {
		thumbnailEncoding.Format = "webp"
	}
	previewEncoding.Progressive = false
	thumbnailEncoding.Progressive = false
	preview := s.imageFile(asset, "preview", previewEncoding, false, false)
	thumbnail := s.imageFile(asset, "thumbnail", thumbnailEncoding, false, false)
	if err = s.folders.EnsureWorkerFolders(ctx, preview.Path); err != nil {
		return generated, err
	}
	if asset.Video == nil {
		return generated, fmt.Errorf("Missing video metadata for asset %s", asset.ID)
	}
	tonemap, err := s.videoConfig.WorkerThumbnailTonemap(ctx)
	if err != nil {
		return generated, err
	}
	if err = s.video.RenderWorkerThumbnailVideo(ctx, asset.OriginalPath, preview.Path, *asset.Video, image.Preview.Size, tonemap); err != nil {
		return generated, err
	}
	if err = s.video.RenderWorkerThumbnailVideo(ctx, asset.OriginalPath, thumbnail.Path, *asset.Video, image.Thumbnail.Size, tonemap); err != nil {
		return generated, err
	}
	pixels, err := s.renderer.DecodeWorkerThumbnail(ctx, preview.Path, ports.WorkerThumbnailDecodeOptions{Colorspace: image.Colorspace, ProcessInvalidImages: s.processInvalid})
	if err != nil {
		return generated, err
	}
	defer func() { err = errors.Join(err, pixels.Release()) }()
	generated.hash, err = s.renderer.HashWorkerThumbnail(ctx, pixels, nil)
	if err != nil {
		return generated, err
	}
	generated.files = []ports.WorkerThumbnailFile{preview, thumbnail}
	generated.width, generated.height = float64(asset.Video.Width), float64(asset.Video.Height)
	return generated, nil
}

// syncFiles 按原第一次type/edited匹配及旧记录顺序独立upsert、delete、排队FileDelete，不自行删除媒体。
func (s *WorkerAssetThumbnails) syncFiles(ctx context.Context, oldFiles, newFiles []ports.WorkerThumbnailFile) error {
	keep := make([]bool, len(oldFiles))
	upserts := []ports.WorkerThumbnailFile{}
	paths := []string{}
	for _, file := range newFiles {
		index := -1
		for i, old := range oldFiles {
			if old.Type == file.Type && old.IsEdited == file.IsEdited {
				index = i
				keep[i] = true
				break
			}
		}
		if index < 0 {
			upserts = append(upserts, file)
			continue
		}
		old := oldFiles[index]
		if old.Path != file.Path || old.IsProgressive != file.IsProgressive || old.IsTransparent != file.IsTransparent {
			upserts = append(upserts, file)
			if old.Path != file.Path {
				paths = append(paths, old.Path)
			}
		}
	}
	if len(upserts) > 0 {
		if err := s.store.UpsertWorkerThumbnailFiles(ctx, upserts); err != nil {
			return err
		}
	}
	deletes := []string{}
	for i, old := range oldFiles {
		if !keep[i] {
			deletes = append(deletes, old.ID)
			paths = append(paths, old.Path)
		}
	}
	if len(deletes) > 0 {
		if err := s.store.DeleteWorkerThumbnailFiles(ctx, deletes); err != nil {
			return err
		}
	}
	if len(paths) > 0 {
		return s.jobs.DeleteAssetFiles(ctx, paths)
	}
	return nil
}

// workerThumbnailDimensions 保留原Number(orientation)及缺尺寸的0×0，不从缩略图猜原片尺寸。
func workerThumbnailDimensions(exif ports.WorkerThumbnailExif) (float64, float64) {
	width, height := exif.Width, exif.Height
	if width == 0 || height == 0 {
		return 0, 0
	}
	if exif.Orientation != nil {
		value, _ := strconv.ParseFloat(strings.TrimSpace(*exif.Orientation), 64)
		switch value {
		case 5, 6, 7, 8, -90, 90:
			return height, width
		}
	}
	return width, height
}

// workerThumbnailOverlap 保留零面积除法的NaN/Inf，使>=0.5判断与JS保持一致。
func workerThumbnailOverlap(x1, y1, x2, y2 float64, crop domain.FaceEditParameters) bool {
	overlap := math.Max(0, math.Min(x2, crop.X+crop.Width)-math.Max(x1, crop.X)) * math.Max(0, math.Min(y2, crop.Y+crop.Height)-math.Max(y1, crop.Y))
	return overlap/((x2-x1)*(y2-y1)) >= 0.5
}

// edited 先产生真实编辑图，再独立提交脸和OCR可见性；无编辑时恢复可见性，OCR搜索仍执行原UPDATE。
func (s *WorkerAssetThumbnails) edited(ctx context.Context, asset ports.WorkerThumbnailAssetData, image ports.WorkerThumbnailImagePolicy) (*workerThumbnailGenerated, error) {
	if asset.Type != "IMAGE" || (len(asset.Files) == 0 && len(asset.Edits) == 0) {
		return nil, nil
	}
	var generated *workerThumbnailGenerated
	if len(asset.Edits) > 0 {
		value, err := s.renderImage(ctx, asset, image, true)
		if err != nil {
			return nil, err
		}
		generated = &value
	}
	var crop *domain.FaceEditParameters
	for _, edit := range asset.Edits {
		if edit.Action == "crop" {
			value := edit.Parameters
			crop = &value
			break
		}
	}
	width, height := workerThumbnailDimensions(asset.Exif)
	faces, err := s.store.WorkerThumbnailFaces(ctx, asset.ID)
	if err != nil {
		return nil, err
	}
	boxes, err := s.store.WorkerThumbnailOCR(ctx, asset.ID)
	if err != nil {
		return nil, err
	}
	visible, hidden := []string{}, []string{}
	for _, face := range faces {
		if crop == nil {
			if !face.IsVisible {
				visible = append(visible, face.ID)
			}
		} else if workerThumbnailOverlap(face.X1/face.Width*width, face.Y1/face.Height*height, face.X2/face.Width*width, face.Y2/face.Height*height, *crop) {
			visible = append(visible, face.ID)
		} else {
			hidden = append(hidden, face.ID)
		}
	}
	if err = s.store.SetWorkerThumbnailFaces(ctx, visible, hidden); err != nil {
		return nil, err
	}
	visible, hidden = []string{}, []string{}
	tokens := []string{}
	for _, box := range boxes {
		selected := crop == nil || workerThumbnailOverlap(math.Min(math.Min(box.X1, box.X2), math.Min(box.X3, box.X4))*width, math.Min(math.Min(box.Y1, box.Y2), math.Min(box.Y3, box.Y4))*height, math.Max(math.Max(box.X1, box.X2), math.Max(box.X3, box.X4))*width, math.Max(math.Max(box.Y1, box.Y2), math.Max(box.Y3, box.Y4))*height, *crop)
		if crop == nil {
			if !box.IsVisible {
				visible = append(visible, box.ID)
			}
		} else if selected {
			visible = append(visible, box.ID)
		} else {
			hidden = append(hidden, box.ID)
		}
		if selected {
			if text := domain.OCRSearchTokens(box.Text); text != "" {
				tokens = append(tokens, text)
			}
		}
	}
	if err = s.store.SetWorkerThumbnailOCR(ctx, asset.ID, visible, hidden, strings.Join(tokens, " ")); err != nil {
		return nil, err
	}
	return generated, nil
}

// generate 保留video/GIF优先、编辑图覆盖hash及独立文件同步顺序，不在普通任务更新宽高。
func (s *WorkerAssetThumbnails) generate(ctx context.Context, asset ports.WorkerThumbnailAssetData, image ports.WorkerThumbnailImagePolicy) (domain.WorkerJobOutcome, error) {
	var generated workerThumbnailGenerated
	var err error
	if asset.Type == "VIDEO" || strings.HasSuffix(strings.ToLower(asset.OriginalFileName), ".gif") {
		generated, err = s.renderVideo(ctx, asset, image)
	} else if asset.Type == "IMAGE" {
		generated, err = s.renderImage(ctx, asset, image, false)
	} else {
		return domain.WorkerJobSkipped, nil
	}
	if err != nil {
		return "", err
	}
	edited, err := s.edited(ctx, asset, image)
	if err != nil {
		return "", err
	}
	if edited != nil {
		generated.files = append(generated.files, edited.files...)
		generated.hash = edited.hash
	}
	if err = s.syncFiles(ctx, asset.Files, generated.files); err != nil {
		return "", err
	}
	if !bytes.Equal(asset.Thumbhash, generated.hash) || asset.Thumbhash == nil {
		if err = s.store.SaveWorkerThumbnailHash(ctx, asset.ID, generated.hash); err != nil {
			return "", err
		}
	}
	if generated.histogram != nil && s.OnHistogram != nil {
		s.OnHistogram(ctx, asset, generated.histogram)
	}
	return domain.WorkerJobSuccess, nil
}

// edit 保留删旧编辑文件在fallback解码之前、hash与尺寸分开提交，失败不回滚先前文件登记或可见性。
func (s *WorkerAssetThumbnails) edit(ctx context.Context, asset ports.WorkerThumbnailAssetData, image ports.WorkerThumbnailImagePolicy) (outcome domain.WorkerJobOutcome, err error) {
	generated, err := s.edited(ctx, asset, image)
	if err != nil {
		return "", err
	}
	old := []ports.WorkerThumbnailFile{}
	for _, file := range asset.Files {
		if file.IsEdited {
			old = append(old, file)
		}
	}
	files := []ports.WorkerThumbnailFile{}
	if generated != nil {
		files = generated.files
	}
	if err = s.syncFiles(ctx, old, files); err != nil {
		return "", err
	}
	var hash []byte
	width, height := workerThumbnailDimensions(asset.Exif)
	if generated != nil {
		hash = generated.hash
		width, height = generated.width, generated.height
	} else {
		decoded, decodeErr := s.extract(ctx, asset, image, false)
		if decodeErr != nil {
			return "", decodeErr
		}
		defer func() { err = errors.Join(err, decoded.close()) }()
		hash, err = s.renderer.HashWorkerThumbnail(ctx, decoded.pixels, nil)
		if err != nil {
			return "", err
		}
	}
	if !bytes.Equal(asset.Thumbhash, hash) || asset.Thumbhash == nil {
		if err = s.store.SaveWorkerThumbnailHash(ctx, asset.ID, hash); err != nil {
			return "", err
		}
	}
	if err = s.store.SaveWorkerThumbnailDimensions(ctx, asset.ID, width, height); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}

// 原生工具按短边缩放，超长截图需同时约束长边，保持原片和全尺寸输出不变。
func boundedThumbnailSize(width, height, size int) int {
	long, short := max(width, height), min(width, height)
	if long <= 8192 || short <= 0 || size <= 0 {
		return size
	}
	return min(size, max(1, int(8192*int64(short)/int64(long))))
}
