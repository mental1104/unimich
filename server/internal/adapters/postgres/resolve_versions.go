package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

type resolveReference struct {
	Project  string `json:"project"`
	Timeline string `json:"timeline"`
}

var resolveID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

func resolveUpload(in domain.MediaCreate) (resolveReference, bool) {
	if in.PersonalUpload && in.File.Type == "VIDEO" && in.LibraryID == nil && in.Visibility == "timeline" && in.MotionID == nil {
		for _, m := range in.Metadata {
			if m.Key != "unimich.editor" {
				continue
			}
			var data struct {
				Editor  string
				Resolve resolveReference
			}
			if json.Unmarshal(m.Value, &data) == nil && data.Editor == "Resolve" && resolveID.MatchString(data.Resolve.Project) && resolveID.MatchString(data.Resolve.Timeline) {
				return data.Resolve, true
			}
		}
	}
	return resolveReference{}, false
}

// Serialize first exports too. Only a server-written marker may link existing assets.
// A timeline resumes its own tip. A new timeline forks from the current cover.
func appendResolveVersion(ctx context.Context, tx pgx.Tx, owner, id string, ref resolveReference) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "resolve:"+owner+":"+ref.Project); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT a.id::text,coalesce(a."stackId"::text,''),m.value->>'timeline',a.id IS NOT DISTINCT FROM s."primaryAssetId"
 FROM asset_metadata m JOIN asset a ON a.id=m."assetId" LEFT JOIN stack s ON s.id=a."stackId" AND s."ownerId"=a."ownerId"
 WHERE m.key='fork.resolve-version' AND m.value->>'project'=$1 AND a."ownerId"=$2 AND a.type='VIDEO'
 AND a."deletedAt" IS NULL AND a.visibility='timeline' AND a."libraryId" IS NULL
 ORDER BY m."updatedAt" DESC,a.id FOR UPDATE OF a`, ref.Project, owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	var group, parent, cover, first string
	count := 0
	for rows.Next() {
		var member, g, t string
		var primary bool
		if err = rows.Scan(&member, &g, &t, &primary); err != nil {
			return err
		}
		if count == 0 {
			first = member
			group = g
		}
		// Respect manual detaches and merges. Never absorb unrelated groups.
		if g != group || count > 0 && g == "" {
			return nil
		}
		if parent == "" && t == ref.Timeline {
			parent = member
		}
		if primary {
			cover = member
		}
		count++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	q := sqlcgen.New(tx)
	if count > 0 {
		ids := []string{id}
		if group == "" {
			group, err = q.CreateStack(ctx, sqlcgen.CreateStackParams{OwnerId: owner, PrimaryAssetId: id})
			if err != nil {
				return err
			}
			ids = append(ids, first)
			cover = first
		} else {
			if cover == "" {
				return nil
			}
			var total int
			if err = tx.QueryRow(ctx, `SELECT count(*) FROM asset WHERE "stackId"=$1`, group).Scan(&total); err != nil {
				return err
			}
			if total != count {
				return nil
			}
			if err = q.UpdateStackPrimary(ctx, sqlcgen.UpdateStackPrimaryParams{ID: group, PrimaryID: &id}); err != nil {
				return err
			}
		}
		if parent == "" {
			parent = cover
		}
		if err = q.AssignStackMembers(ctx, sqlcgen.AssignStackMembersParams{Ids: ids, StackID: &group, UpdatedAt: time.Now().UTC()}); err != nil {
			return err
		}
		edge, _ := json.Marshal(map[string][]string{"parents": {fmt.Sprintf("%x", sha256.Sum256([]byte(group+":"+parent)))}})
		if err = q.CreateMediaMetadata(ctx, sqlcgen.CreateMediaMetadataParams{AssetId: id, Key: "fork.version-lineage", Value: edge}); err != nil {
			return err
		}
	}
	value, _ := json.Marshal(ref)
	return q.CreateMediaMetadata(ctx, sqlcgen.CreateMediaMetadataParams{AssetId: id, Key: "fork.resolve-version", Value: value})
}
