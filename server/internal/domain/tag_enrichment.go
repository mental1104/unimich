package domain

import (
	"encoding/json"
	"time"
)

type TagRuleDraft struct {
	AutoTag    bool            `json:"autoTag,omitempty"`
	Exclusive  bool            `json:"exclusive,omitempty"`
	Name       string          `json:"name"`
	TagID      string          `json:"tagId"`
	Conditions json.RawMessage `json:"conditions"`
	History    bool            `json:"history"`
	Preview    string          `json:"preview,omitempty"`
}
type TagRule struct {
	Tagged  int64     `json:"tagged"`
	Created time.Time `json:"created"`
	DAGNode string    `json:"dagNode,omitempty"`
	TagRuleDraft
	ID       string     `json:"id"`
	Enabled  bool       `json:"enabled"`
	Checked  *time.Time `json:"checked"`
	Failures int        `json:"failures"`
	Matches  int64      `json:"matches"`
}
type TagRulePreview struct {
	Count    int64    `json:"count"`
	Existing int64    `json:"existing"`
	Samples  []string `json:"samples"`
	Revision string   `json:"revision"`
}
type TagRuleProgress struct {
	Total   int64      `json:"total"`
	Enabled int64      `json:"enabled"`
	Failed  int64      `json:"failed"`
	Due     int64      `json:"due"`
	Last    *time.Time `json:"last"`
}
