package application

import (
	"bytes"
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"path/filepath"
	"strings"
	"time"
)

// SyncOAuth 在ctx下转换提供方data并更新user头像，失败由OAuth调用方吞掉，不能伪造更新成功。
// 原流程按图片内容解码而不验证URL扩展名；临时输入仍只写入该用户的随机文件，由原worker回收。
func (s *UserImages) SyncOAuth(ctx context.Context, user domain.User, data []byte) error {
	input, err := s.files.StageProfileImage(ctx, user.ID, "oauth-picture", ".bin", bytes.NewReader(data))
	if err != nil {
		return err
	}
	_, err = s.Create(ctx, domain.Actor{User: user}, input)
	if err != nil {
		_ = s.DiscardInput(input)
	}
	return err
}

// UserImages 管理头像引用和原 worker 文件删除；读取已鉴权用户可见的公开头像，不扩大为用户数据目录读取。
type UserImages struct {
	store  ports.UserImageStore
	files  ports.UserImageFiles
	jobs   ports.AssetFileJobs
	policy ports.UserImagePolicy
}

// NewUserImages 注入 store/files/jobs/policy，原生处理与当前配置分离；连接和文件根目录归装配层。
func NewUserImages(store ports.UserImageStore, files ports.UserImageFiles, jobs ports.AssetFileJobs, policy ports.UserImagePolicy) *UserImages {
	return &UserImages{store: store, files: files, jobs: jobs, policy: policy}
}

// Stage 在 ctx 下验证 actor 的原 profile 扩展名并流式写入 reader；name 只作类型判断和错误消息，不作为路径。
func (s *UserImages) Stage(ctx context.Context, actor domain.Actor, name string, reader io.Reader) (domain.StagedMedia, error) {
	extension := strings.ToLower(filepath.Ext(name))
	switch extension {
	case ".avif", ".dng", ".heic", ".heif", ".jfif", ".jpeg", ".jpg", ".png", ".webp", ".svg":
	default:
		return domain.StagedMedia{}, fault(domain.Invalid, "Unsupported file type "+name)
	}
	return s.files.StageProfileImage(ctx, actor.User.ID, name, extension, reader)
}

// DiscardInput 将未引用的本请求 file 交给原 worker；独立短超时使已取消的 HTTP 请求仍能安排清理。
func (s *UserImages) DiscardInput(file domain.StagedMedia) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.jobs.DeleteAssetFiles(ctx, []string{file.Path})
}

// Create 在 ctx 下为 actor 原生生成头像，再保存引用并安排输入/旧图清理；数据库失败不盲删可能已提交的输出。
func (s *UserImages) Create(ctx context.Context, actor domain.Actor, input domain.StagedMedia) (domain.User, error) {
	old, e := s.store.UserByID(ctx, actor.User.ID)
	if e != nil {
		return domain.User{}, userError(e)
	}
	options, e := s.policy.ProfileImageOptions(ctx)
	var output domain.StagedMedia
	if e == nil {
		output, e = s.files.GenerateProfileImage(ctx, actor.User.ID, input, options)
	}
	if e != nil {
		if cleanupErr := s.DiscardInput(input); cleanupErr != nil {
			return domain.User{}, cleanupErr
		}
		return domain.User{}, fault(domain.Invalid, "Unable to process profile image")
	}
	user, e := s.store.SetUserProfileImage(ctx, actor.User.ID, output.Path, time.Now().UTC())
	if e != nil {
		return domain.User{}, userError(e)
	}
	paths := []string{input.Path}
	if old.ProfileImagePath != "" {
		paths = append(paths, old.ProfileImagePath)
	}
	if e = s.jobs.DeleteAssetFiles(ctx, paths); e != nil {
		return domain.User{}, e
	}
	return user, nil
}

// Read 在 ctx 下读取 id 的当前头像文件；路由先验证 userProfileImage.read，不要求头像属于当前用户。
func (s *UserImages) Read(ctx context.Context, id string) (MediaDownload, error) {
	user, e := s.store.UserByID(ctx, id)
	if errors.Is(e, ports.ErrNotFound) || (e == nil && user.ProfileImagePath == "") {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	if e != nil {
		return MediaDownload{}, e
	}
	stream, stat, e := s.files.OpenMedia(ctx, user.ProfileImagePath)
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	return MediaDownload{Stream: stream, Stat: stat, ContentType: domain.MediaMIME(user.ProfileImagePath)}, nil
}

// Delete 在 ctx 下清除 actor 本人的头像，再把旧路径投递原 FileDelete；持久化与排队沿用原顺序，不假造文件已删。
func (s *UserImages) Delete(ctx context.Context, actor domain.Actor) error {
	user, e := s.store.UserByID(ctx, actor.User.ID)
	if e != nil {
		return userError(e)
	}
	if user.ProfileImagePath == "" {
		return fault(domain.Invalid, "Can't delete a missing profile Image")
	}
	if _, e = s.store.SetUserProfileImage(ctx, user.ID, "", time.Now().UTC()); e != nil {
		return userError(e)
	}
	return s.jobs.DeleteAssetFiles(ctx, []string{user.ProfileImagePath})
}
