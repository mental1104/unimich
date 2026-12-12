package postgres

import (
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

func TestAssembleAlbumViews(t *testing.T) {
	if out := assembleAlbumViews(nil, nil, nil); out == nil || len(out) != 0 {
		t.Fatal("empty list must serialize as []")
	}
	albums := []domain.Album{{ID: "second"}, {ID: "empty"}, {ID: "first"}}
	members := []sqlcgen.ListAlbumMembersRow{
		{AlbumId: "empty", ID: "solo", Role: "owner"},
		{AlbumId: "first", ID: "owner", Role: "owner", HasSharedLink: true},
		{AlbumId: "first", ID: "editor", Role: "editor", HasSharedLink: true},
		{AlbumId: "second", ID: "other", Role: "owner"},
	}
	now := time.Now()
	stats := []sqlcgen.ListAlbumMetadataRow{{AlbumId: "first", Count: 3, StartDate: now, EndDate: now, LastModified: now}, {AlbumId: "second", Count: 1, StartDate: now.Add(time.Hour)}}
	views := assembleAlbumViews(albums, members, stats)
	if len(views) != 3 || views[0].Album.ID != "second" || views[0].HasSharedLink || views[0].Metadata.Count != 1 || !views[0].Metadata.Start.Equal(now.Add(time.Hour)) {
		t.Fatal("list order or grouping changed")
	}
	if views[1].Album.ID != "empty" || views[1].Metadata != (domain.AlbumMetadata{}) || len(views[1].Members) != 1 {
		t.Fatal("empty album metadata changed")
	}
	v := views[2]
	if !v.HasSharedLink || len(v.Members) != 2 || v.Members[0].User.ID != "owner" || v.Members[1].Role != "editor" || v.Metadata.Count != 3 || !v.Metadata.Start.Equal(now) || !v.Metadata.End.Equal(now) || !v.Metadata.LastModified.Equal(now) {
		t.Fatal("members, sharing or dates changed")
	}
}
