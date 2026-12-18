package main

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type selection struct {
	filters
	Scope              string `json:"scope,omitempty" jsonschema:"visible (default) = owner plus in-timeline partners. owner = your own. shared = in-timeline partners only."`
	Timezone           string `json:"timezone,omitempty" jsonschema:"IANA timezone for day boundaries. Default Asia/Shanghai. takenAfter inclusive and takenBefore exclusive use explicit RFC3339 offsets."`
	Extension          string `json:"extension,omitempty" jsonschema:"File extension e.g. nef"`
	IncludeArchived    bool   `json:"includeArchived,omitempty" jsonschema:"Include your own archived items only when explicitly requested."`
	ExcludeScreenshots bool   `json:"excludeScreenshots,omitempty" jsonschema:"Best effort by file name and screen dimensions."`
	Deduplication      string `json:"deduplication,omitempty" jsonschema:"original (default), rawJpeg (prefer RAW for unambiguous same name/time/model pairs), burst (first in each camera auto-stack). Applied before grouping and summing storage."`
	Limit              int    `json:"limit,omitempty" jsonschema:"Number of groups. Default 500, max 1000."`
	Offset             int    `json:"offset,omitempty" jsonschema:"Omit on first call. Continue at nextOffset only when present."`
}
type aggregation struct {
	selection
	GroupBy    []string  `json:"groupBy,omitempty" jsonschema:"Up to four dimensions: year, month (YYYY-MM), day, type, make, model, lensModel, extension, focalLength, fNumber, iso, exposureTime, rating, city, country. Omit for totals."`
	Metrics    []string  `json:"metrics,omitempty" jsonschema:"count (default), totalSize (known bytes), missingSize, distinctDays, favoriteCount, favoriteRate (0-1), rawJpegPairs, burstGroups, captureCount (estimated after pairing and camera bursts; use original mode without groupBy for capture metrics)."`
	BucketBy   string    `json:"bucketBy,omitempty" jsonschema:"Optional numeric groupBy dimension to bin: focalLength, fNumber or iso. Omit for exact values including zoom endpoints."`
	Boundaries []float64 `json:"boundaries,omitempty" jsonschema:"1-30 positive increasing bucket edges. Intervals are lower-inclusive and upper-exclusive."`
}
type enumeration struct {
	selection
	Field string `json:"field" jsonschema:"One field: make, model, lensModel, extension, type, focalLength, fNumber, iso, exposureTime, rating, city, country, year, month or day."`
}
type table struct {
	Columns       []string `json:"columns"`
	Rows          [][]any  `json:"rows"`
	Timezone      string   `json:"timezone"`
	Scope         string   `json:"scope"`
	Deduplication string   `json:"deduplication"`
	NextOffset    *int     `json:"nextOffset,omitempty"`
}

func (l library) aggregate(ctx context.Context, _ *mcp.CallToolRequest, q aggregation) (*mcp.CallToolResult, table, error) {
	var result table
	err := l.post(ctx, "aggregate", q, &result)
	if err == nil && (len(result.Columns) == 0 || result.Rows == nil) {
		err = unavailable
	}
	return nil, result, err
}

func (l library) addAggregateTools(server *mcp.Server) {
	mcp.AddTool(server, tool("aggregate_assets", "Compute full-library statistics in one server query. Prefer year + model + type together for camera trends. Rows follow columns, ordered by descending file count. Null indicates missing metadata. Do not sum distinctDays across groups."), l.aggregate)
	mcp.AddTool(server, tool("list_metadata_values", "List real metadata values with counts in the selected scope. Use before filtering instead of guessing camera or lens names. Null means missing. Rows follow columns."), func(ctx context.Context, r *mcp.CallToolRequest, q enumeration) (*mcp.CallToolResult, table, error) {
		if q.Field == "" {
			return nil, table{}, errors.New("field is required")
		}
		return l.aggregate(ctx, r, aggregation{selection: q.selection, GroupBy: []string{q.Field}, Metrics: []string{"count"}})
	})
}
