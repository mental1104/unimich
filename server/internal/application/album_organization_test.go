package application

import "testing"

func TestAlbumOrganizationOptions(t *testing.T) {
	const id = "12345678-aaaa-4444-9999-000000000000"
	for _, c := range []struct {
		key, value string
		ok         bool
	}{
		{"group:Camera", "false", true}, {"group:截图", "true", true}, {"group:", "false", false}, {"group:Camera", "inherit", false}, {"album:" + id, "inherit", true}, {"smart:" + id, "true", true}, {"smart:bad", "false", false}, {"album:" + id, "other", false}, {"other:" + id, "true", false},
	} {
		if validBrowseOption("album-organization", c.key, c.value) != c.ok {
			t.Error(c)
		}
	}
}
