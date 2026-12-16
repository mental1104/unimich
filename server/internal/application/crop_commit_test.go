package application

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// 模拟首次入队失败后，同一个版本已经处于可见状态，需要继续派发但不能再导入文件。
type cropCommitProbe struct {
	ports.AssetReadStore
	ports.PhotoEditCommitStore
	ports.PhotoEditStore
	ports.MetadataJobs
	calls []string
}

func (p *cropCommitProbe) AssetDetail(context.Context, string, string, bool) (domain.AssetDetail, error) {
	return domain.AssetDetail{OwnerID: "owner", Visibility: "timeline"}, nil
}
func (p *cropCommitProbe) AppendPhotoEditStack(_ context.Context, owner, src, id string) (string, bool, error) {
	if owner != "owner" || src != "source" || id != "child" {
		return "", false, errors.New("incorrect version")
	}
	p.calls = append(p.calls, "stack")
	return "group", false, nil
}
func (p *cropCommitProbe) QueueAssetTasks(_ context.Context, ids []string, name string, force bool) error {
	if !slices.Equal(ids, []string{"child"}) || force {
		return errors.New("incorrect dispatch")
	}
	p.calls = append(p.calls, name)
	return nil
}
func (p *cropCommitProbe) ExtractMetadata(_ context.Context, id, kind string) (string, error) {
	p.calls = append(p.calls, kind)
	if len(p.calls) == 3 {
		return "", errors.New("queue unavailable")
	}
	return id, nil
}
func (p *cropCommitProbe) CommitPhotoEditVersion(_ context.Context, id string, at time.Time) (domain.PhotoEditVersion, error) {
	p.calls = append(p.calls, "commit")
	return domain.PhotoEditVersion{ID: id, CommittedAt: &at}, nil
}
func TestCropCommitResumesAfterQueueFailure(t *testing.T) {
	p := &cropCommitProbe{}
	c := PhotoEditCommitter{store: p, service: &PhotoEdit{assets: p, versions: p}, media: &Media{jobs: p}, tasks: p}
	actor := domain.Actor{User: domain.User{ID: "owner"}}
	row := domain.PhotoEditVersion{ID: "child", AssetID: "source", OwnerID: "owner"}
	if _, err := c.publish(t.Context(), actor, row, time.Time{}); err == nil {
		t.Fatal("acknowledged a missing analysis job")
	}
	result, err := c.publish(t.Context(), actor, row, time.Time{})
	if err != nil || result.ID != "child" || result.CommittedAt == nil || !slices.Equal(p.calls, []string{"stack", "metadata-extraction", "IMAGE", "stack", "metadata-extraction", "IMAGE", "commit"}) {
		t.Fatal(err, p.calls)
	}
}

type cropAccessProbe struct {
	ports.AssetReadStore
	ports.AssetUpdateStore
	source domain.AssetDetail
}

func (p cropAccessProbe) CanReadMedia(context.Context, string, string, bool) (bool, error) {
	return true, nil
}
func (p cropAccessProbe) MutableAssetIDs(context.Context, string, []string, bool) ([]string, error) {
	return []string{"source"}, nil
}
func (p cropAccessProbe) AssetDetail(context.Context, string, string, bool) (domain.AssetDetail, error) {
	return p.source, nil
}

func TestCropValidatesBeforeOpeningFiles(t *testing.T) {
	actor := domain.Actor{User: domain.User{ID: "owner"}}
	edit := domain.AssetEdit{Action: "crop", Parameters: []byte(`{"x":0,"y":0,"width":5,"height":5}`)}
	live := "video"
	for _, source := range []domain.AssetDetail{
		{OwnerID: "other", Type: "IMAGE", Visibility: "timeline", Hash: []byte("a")},
		{OwnerID: "owner", Type: "IMAGE", Visibility: "hidden", Hash: []byte("a")},
		{OwnerID: "owner", Type: "IMAGE", Visibility: "timeline", Hash: []byte("b")},
		{OwnerID: "owner", Type: "IMAGE", Visibility: "timeline", Hash: []byte("a"), LivePhotoVideoID: &live},
	} {
		p := cropAccessProbe{source: source}
		c := PhotoEditCommitter{update: &AssetUpdate{store: p}, service: &PhotoEdit{root: t.TempDir(), assets: p, read: &AssetRead{store: p}}}
		if _, err := c.Crop(t.Context(), actor, nil, "source", "YQ==", []domain.AssetEdit{edit}); err == nil {
			t.Fatal("invalid source accepted")
		}
	}
}
