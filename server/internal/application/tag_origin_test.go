package application

import (
	"github.com/mental1104/immich/server/internal/domain"
	"testing"
)

func TestTagOrigin(t *testing.T) {
	for want, actor := range map[string]domain.Actor{
		"manual": {Session: &domain.Session{}},
		"api":    {Key: &domain.APIKey{}},
		"rule":   {},
	} {
		if got := tagOrigin(actor); got != want {
			t.Fatalf("got %s want %s", got, want)
		}
	}
}
