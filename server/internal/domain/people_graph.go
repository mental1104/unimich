package domain

type PeopleEdge struct {
	Days       int            `json:"days"`
	NearbyDays int            `json:"nearbyDays,omitempty"`
	Samples    []PeopleSample `json:"-"`
	From       string         `json:"from"`
	To         string         `json:"to"`
	Kind       string         `json:"kind"`
	Count      int            `json:"count"`
	Events     int            `json:"events"`
	Photo      string         `json:"photo"`
	Other      string         `json:"other,omitempty"`
	GapSeconds int64          `json:"gapSeconds,omitempty"`
}

type PeopleSample struct {
	Photo      string `json:"photo"`
	Other      string `json:"other,omitempty"`
	At         int64  `json:"at"`
	GapSeconds int64  `json:"gapSeconds,omitempty"`
	Nearby     bool   `json:"nearby,omitempty"`
}
