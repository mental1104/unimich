package domain

import "time"

type ThumbnailIssue struct {
	ID       string     `json:"id"`
	Path     string     `json:"path"`
	Status   string     `json:"status"`
	Reason   string     `json:"reason"`
	Attempts int        `json:"attempts"`
	Last     *time.Time `json:"last"`
}
