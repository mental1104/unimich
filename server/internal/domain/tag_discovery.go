package domain

type DiscoveredTag struct {
	Name       string   `json:"name"`
	Samples    []string `json:"samples"`
	Days       int      `json:"days"`
	Similarity int      `json:"similarity"`
}
type TagDiscovery struct {
	DAGNode    string          `json:"dagNode"`
	Model      string          `json:"model"`
	Scanned    int             `json:"scanned"`
	Duplicates int             `json:"duplicates"`
	Unchecked  int             `json:"unchecked"`
	Candidates []DiscoveredTag `json:"candidates"`
}
