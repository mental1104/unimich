package application

import "testing"

func TestWebPeoplePreference(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	if !validBrowseOption("people", "order", id) || validBrowseOption("people", "order", id+","+id) || validBrowseOption("people", "order", "bad") || validBrowseOption("people", "sort", "latest") || !validBrowseOption("people-timeline", id, "false") || validBrowseOption("people-timeline", "bad", "true") {
		t.Fatal("people snapshot scope")
	}
}
