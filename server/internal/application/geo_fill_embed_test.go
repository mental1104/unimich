package application

import (
	"context"
	"io"
	"os"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// 未提供的接口应永远不会在拒绝或重放时调用，例如版本发布和打开共享文件。
type geoEmbedProbe struct {
	ports.AssetReadStore
	ports.AssetUpdateStore
	ports.PhotoEditCommitStore
	ports.GeoFillOriginalStore
	ports.UploadFiles
	ports.GeoFillFiles
	ports.ContentUploadGate
	ports.RecoveredMediaReader
	source             domain.AssetDetail
	confirmed, mutable bool
	opens, discarded   int
}

func (p *geoEmbedProbe) CanReadMedia(context.Context, string, string, bool) (bool, error) {
	return true, nil
}
func (p *geoEmbedProbe) AssetDetail(context.Context, string, string, bool) (domain.AssetDetail, error) {
	return p.source, nil
}
func (p *geoEmbedProbe) MutableAssetIDs(context.Context, string, []string, bool) ([]string, error) {
	if p.mutable {
		return []string{p.source.ID}, nil
	}
	return nil, nil
}
func (p *geoEmbedProbe) ReadGeoFillOriginal(context.Context, string, string, string, string) (ports.GeoFillOriginal, error) {
	return ports.GeoFillOriginal{Embedded: p.confirmed, SHA1: []byte("different")}, nil
}
func (p *geoEmbedProbe) AssetFile(context.Context, string, string, bool) (domain.AssetFileSelection, error) {
	return domain.AssetFileSelection{OriginalPath: p.source.OriginalPath, OriginalName: p.source.OriginalName}, nil
}
func (p *geoEmbedProbe) OpenMedia(_ context.Context, path string) (io.ReadSeekCloser, domain.MediaFileStat, error) {
	p.opens++
	file, err := os.Open(path)
	return file, domain.MediaFileStat{Size: 5}, err
}
func (p *geoEmbedProbe) Stage(ctx context.Context, _ string, _ string, _ string, _ string, r io.Reader) (domain.StagedMedia, error) {
	e, err := domain.InspectUploadStream(ctx, r)
	return domain.StagedMedia{Evidence: &e, Size: e.Size, Hash: e.FileSHA1}, err
}
func (p *geoEmbedProbe) Discard(context.Context, domain.StagedMedia) error { p.discarded++; return nil }

func TestGeoFillEmbedGuards(t *testing.T) {
	id, owner, batch := domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID()
	p := &geoEmbedProbe{mutable: true}
	read := NewAssetRead(p, p, nil)
	c := &PhotoEditCommitter{service: NewPhotoEdit("", false, read, p, nil, nil), media: &Media{files: p, content: p}, update: &AssetUpdate{store: p}, store: p}
	ctx := context.Background()
	actor := domain.Actor{User: domain.User{ID: owner}}
	source := domain.AssetDetail{ID: id, OwnerID: owner, Type: "IMAGE", OriginalName: "a.jpg", Visibility: "timeline", OriginalPath: t.TempDir() + "/a.jpg"}
	for _, change := range []func(){
		func() { p.source.OriginalName = "a.NEF" },
		func() { p.source.LivePhotoVideoID = &batch },
		func() { p.source.OwnerID = domain.NewFutoUUID() },
		func() { p.source.Offline = true },
		func() { p.source.Visibility = "locked" },
		func() { p.mutable = false },
	} {
		p.source = source
		change()
		if c.EmbedGeoFill(ctx, actor, id, batch) == nil || p.opens != 0 {
			t.Fatal("Unwritable source accepted or opened")
		}
	}
	p.source, p.mutable, p.confirmed = source, true, true
	if err := c.EmbedGeoFill(ctx, actor, id, batch); err != nil || p.opens != 0 {
		t.Fatal("Replay opened the original", err)
	}
	p.confirmed = false
	if err := os.WriteFile(source.OriginalPath, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.EmbedGeoFill(ctx, actor, id, batch); err == nil || err.Error() != "Original file changed before GPS write" || p.opens != 1 || p.discarded != 1 {
		t.Fatal("Source change was not safely rejected", err)
	}
}
