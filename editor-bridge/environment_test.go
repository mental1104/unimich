package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestEnvironmentMappings(t *testing.T) {
	for _, win := range []bool{false, true} {
		home, server := "/Users/test", ""
		if win {
			home, server = "", "nas"
		}
		data := ""
		for i, pair := range [][2]string{{"/NAS/UnimichUUID/Originals", "UnimichMedia/Originals"}, {"/Unimich Media", "UnimichMedia/Resolve"}, {"/NAS/UnimichHome/music", "music"}} {
			a, b := "/Users/test"+pair[0], "/nas/home/"+pair[1]
			if win {
				a, b = strings.ReplaceAll("/"+b, "/", "\\"), a
			}
			data += fmt.Sprintf("Site.1.FS.%d.Root = %s\r\nSite.1.FS.%d.MappedRoot = %s\r\n", i, a, i, b)
		}
		if !mappings(data, home, server, win) {
			t.Fatal("missing valid mappings", win)
		}
		for _, bad := range []string{strings.Replace(data, "nas", "other", 1), strings.Replace(data, ".MappedRoot", ".Other", 1), strings.Replace(data, "/Users/test", "/Users/other", 1)} {
			if mappings(bad, home, server, win) {
				t.Fatal("accepted mismatched paths", win)
			}
		}
	}
}

func TestEnvironmentTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	stop := make(chan struct{})
	defer close(stop)
	rows := inspect(ctx, []probe{{"slow", func() (string, string) { <-stop; return "ok", "" }}, {"fast", func() (string, string) { return "ok", "done" }}})
	if rows[0].State != "fail" || rows[1].Detail != "done" {
		t.Fatal(rows)
	}
}
