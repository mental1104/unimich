package domain

type PhotoPair struct {
	First      string `json:"first"`
	Second     string `json:"second"`
	FirstName  string `json:"firstName"`
	SecondName string `json:"secondName"`
	Reason     string `json:"reason"`
}
type PhotoPairPreview struct {
	Checked    int         `json:"checked"`
	Paired     int         `json:"paired"`
	Candidates int         `json:"candidates"`
	Items      []PhotoPair `json:"items"`
}
