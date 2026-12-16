package domain

type PeopleEdge struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Kind       string `json:"kind"`
	Count      int    `json:"count"`
	Events     int    `json:"events"`
	Photo      string `json:"photo"`
	Other      string `json:"other,omitempty"`
	GapSeconds int64  `json:"gapSeconds,omitempty"`
}
