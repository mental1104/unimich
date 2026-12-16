package application

import "testing"

func TestWebPeoplePreference(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	if !validBrowseOption("people", "order", id) || validBrowseOption("people", "order", id+","+id) || validBrowseOption("people", "order", "bad") || validBrowseOption("people", "sort", "latest") || !validBrowseOption("people-timeline", id, "false") || validBrowseOption("people-timeline", "bad", "true") {
		t.Fatal("people snapshot scope")
	}
}

func TestPeopleHeadings(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	for _, title := range []string{"", "家人", "A & B"} {
		if !validBrowseOption("people-headings", id, title) {
			t.Errorf("rejected %q", title)
		}
	}
	for _, title := range []string{"  ", " A", "a\nb", "a\x00b", "1234567890123456789012345678901234567890123456789012345678901"} {
		if validBrowseOption("people-headings", id, title) {
			t.Errorf("accepted %q", title)
		}
	}
	if validBrowseOption("people-headings", "order", "A") || validBrowseOption("people", id, "A") {
		t.Fatal("mixed scopes")
	}
}

func TestPeopleHeadingOrder(t *testing.T) {
	for _, value := range []string{`[]`, `["家人","Friends, family"]`} {
		if !validBrowseOption("people-headings", "headingOrder", value) {
			t.Fatal(value)
		}
	}
	for _, value := range []string{`null`, `{}`, `[""]`, `["A","A"]`, `[" A"]`, `["A\nB"]`, `["A",1]`} {
		if validBrowseOption("people-headings", "headingOrder", value) {
			t.Fatal(value)
		}
	}
}

func TestPeopleIgnoredPreference(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	if !validBrowseOption("people-ignored", id, "true") || !validBrowseOption("people-ignored", id, "false") || validBrowseOption("people-ignored", "order", "true") || validBrowseOption("people-ignored", id, "1") {
		t.Fatal("invalid ignore preference validation")
	}
}
