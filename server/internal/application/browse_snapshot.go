package application

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mental1104/immich/server/internal/domain"
)

var peopleID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// validUUIDOrder 校验逗号分隔的唯一标识，仅相簿顺序允许 smart: 前缀。
func validUUIDOrder(value string, allowSmart bool) bool {
	if value == "" || len(value) > 3700000 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range strings.Split(value, ",") {
		uuid := id
		if allowSmart {
			uuid = strings.TrimPrefix(id, "smart:")
		}
		if !peopleID.MatchString(uuid) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

var browseScope = regexp.MustCompile(`^(album:(smart:)?|person:)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func validPeopleHeading(value string) bool {
	return strings.TrimSpace(value) == value && utf8.RuneCountInString(value) <= 60 && strings.IndexFunc(value, unicode.IsControl) < 0
}

func validBrowseOption(scope, key, value string) bool {
	if scope == "map" {
		return key == "cityMinimum" && (value == "1" || value == "10" || value == "20" || value == "50" || value == "100")
	}
	if scope == "album-organization" {
		kind, id, ok := strings.Cut(key, ":")
		if !ok || id == "" || len(id) > 1024 || strings.TrimSpace(id) != id || strings.ContainsRune(id, 0) {
			return false
		}
		if kind == "group" {
			return value == "true" || value == "false"
		}
		return (kind == "smart" || kind == "album") && peopleID.MatchString(id) && (value == "inherit" || value == "false" || value == "true")
	}
	if scope == "album-order" {
		return key == "order" && validUUIDOrder(value, true)
	}
	if scope == "albums" {
		return key == "categoryOrder" && validUUIDOrder(value, false)
	}
	if scope == "people-graph" {
		if key == "self" {
			return value == "" || peopleID.MatchString(value)
		}
		a, b, ok := strings.Cut(key, ":")
		return ok && a < b && peopleID.MatchString(a) && peopleID.MatchString(b) && (value == "" || value == "confirmed" || value == "rejected")
	}
	if scope == "people" {
		return key == "order" && validUUIDOrder(value, false)
	}
	if scope == "people-headings" {
		if key != "headingOrder" {
			return peopleID.MatchString(key) && validPeopleHeading(value)
		}
		var titles []string
		if len(value) > 3700000 || json.Unmarshal([]byte(value), &titles) != nil || titles == nil {
			return false
		}
		seen := make(map[string]bool, len(titles))
		for _, title := range titles {
			if title == "" || seen[title] || !validPeopleHeading(title) {
				return false
			}
			seen[title] = true
		}
		return true
	}
	if scope == "people-timeline" || scope == "people-ignored" || scope == "smart-hidden" {
		return peopleID.MatchString(key) && (value == "true" || value == "false")
	}
	switch key {
	case "sort":
		return value == "random" || value == "oldest" || value == "latest"
	case "ratings":
		if value == "all" {
			return true
		}
		if len(value) > 11 {
			return false
		}
		var seen [6]bool
		for _, s := range strings.Split(value, ",") {
			if len(s) != 1 || s[0] < '0' || s[0] > '5' || seen[s[0]-'0'] {
				return false
			}
			seen[s[0]-'0'] = true
		}
		return true
	case "media":
		return strings.HasPrefix(scope, "album:") && (value == "all" || value == "IMAGE" || value == "VIDEO")
	case "albumFilter":
		return strings.HasPrefix(scope, "album:") && (value == "all" || value == "favorite")
	}
	return false
}

// 快照是个人偏好，不读取相簿或人物数据，也不授予相应资源的访问权限。
func (s *Identity) BrowseSnapshot(ctx context.Context, actor domain.Actor, scope string) (map[string]string, error) {
	if err := s.Authorize(actor, "userPreference.read", false); err != nil {
		return nil, err
	}
	if scope != "map" && scope != "album-order" && scope != "albums" && scope != "people" && scope != "people-timeline" && scope != "people-ignored" && scope != "album-organization" && scope != "smart-hidden" && scope != "people-graph" && scope != "people-headings" && !browseScope.MatchString(scope) {
		return nil, fault(domain.Invalid, "Invalid scope")
	}
	return s.store.BrowseSnapshot(ctx, actor.User.ID, scope)
}

func (s *Identity) SaveBrowseSnapshot(ctx context.Context, actor domain.Actor, scope string, patch map[string]string, initial bool) error {
	if err := s.Authorize(actor, "userPreference.update", false); err != nil {
		return err
	}
	if (scope != "map" && scope != "album-order" && scope != "albums" && scope != "people" && scope != "people-timeline" && scope != "people-ignored" && scope != "album-organization" && scope != "smart-hidden" && scope != "people-graph" && scope != "people-headings" && !browseScope.MatchString(scope)) || len(patch) == 0 {
		return fault(domain.Invalid, "Invalid snapshot")
	}
	for k, v := range patch {
		if !validBrowseOption(scope, k, v) {
			return fault(domain.Invalid, "Invalid browse option")
		}
	}
	return s.store.MergeBrowseSnapshot(ctx, actor.User.ID, scope, patch, initial)
}
