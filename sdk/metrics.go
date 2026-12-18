package sdk

import "time"

// Metrics reads what was measured about the creatives orc published, from
// an MMP, an ad network or an analytics tool. orc asks it about the creative
// names published to the targets routes.metrics routes to the plugin, and
// matches the rows it returns back by name.
type Metrics interface {
	Fetch(req MetricsRequest) ([]MetricsRow, error)
}

// MetricsInfo describes a metrics plugin. SettleDays is how many days its
// numbers take to settle: each import fetches that many days before the last
// one's end again. Custom declares metrics of its own outside the standard
// vocabulary; one that is not Additive, such as a rate, is never summed.
type MetricsInfo struct {
	SettleDays int                   `json:"settle_days,omitempty"`
	Custom     map[string]MetricInfo `json:"custom,omitempty"`
}

// MetricInfo describes a metric of the plugin's own.
type MetricInfo struct {
	Additive bool `json:"additive"`
}

// MetricsRequest asks for the rows of some creative names over a period.
// Names include the names publishers reported the destination shows, when
// they changed the issued ones.
type MetricsRequest struct {
	Names  []string `json:"names"`
	Period Period   `json:"period"`
}

// Period is a half-open interval: from Start, up to but not including End.
type Period struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// MetricsRow is one measurement of one creative.
//
// Use the standard names where they apply: dimensions network, campaign,
// ad_set, ad, country and platform; metrics impressions, clicks, spend,
// installs and revenue, ratios ctr, cpi and ipm, and cohort metrics named
// <metric>_d<days>, such as roas_d7, with Cohort set to the install date.
type MetricsRow struct {
	// Name is the creative name, as the source reports it; ExternalID the
	// destination's ID for the creative, when the source has it.
	Name       string `json:"name"`
	ExternalID string `json:"external_id,omitempty"`

	Period Period `json:"period"`

	// Cohort is the install date a cohort metric belongs to, 2026-12-14.
	Cohort string `json:"cohort,omitempty"`

	Dimensions map[string]string  `json:"dimensions,omitempty"`
	Metrics    map[string]float64 `json:"metrics"`
}

type metricsResponse struct {
	Rows []MetricsRow `json:"rows"`
}

//go:wasmexport metrics_fetch
func metricsFetch() int32 {
	return handle(func(req MetricsRequest) (metricsResponse, error) {
		if registered == nil || registered.Metrics == nil {
			return metricsResponse{}, Errorf(CodeNotFound, "the plugin registered no metrics source")
		}

		rows, err := registered.Metrics.Fetch(req)
		if rows == nil {
			rows = []MetricsRow{}
		}

		return metricsResponse{Rows: rows}, err
	})
}

// ---- Storage that keeps metrics ----

// StorageInfo describes a storage plugin. Register sets Metrics for a
// Storage that implements MetricsKeeper.
type StorageInfo struct {
	Metrics bool `json:"metrics,omitempty"`
}

// MetricsKeeper is a Storage that keeps metrics itself, instead of orc
// keeping them as blobs in it. orc matches each row to the deliverable
// instance and version its name was issued for, and hands over each import
// as one record; it then asks the storage to aggregate instead of reading
// rows back.
type MetricsKeeper interface {
	// ImportMetrics stores a record's rows. A row replaces a stored row of
	// the same source and key. Return an ID for the import.
	ImportMetrics(rec MetricsRecord) (string, error)

	// QueryMetrics aggregates the stored rows a query selects. Sum additive
	// metrics; recompute ratios from their parts (ctr, cpi, ipm, cpm,
	// roas_d<n>) or leave them out; never sum a metric a record's Custom
	// declares not additive.
	QueryMetrics(q MetricsQuery) (*MetricsResult, error)
}

// MetricsRecord is one import of one source.
type MetricsRecord struct {
	Source     string                `json:"source"`
	Period     Period                `json:"period"`
	MeasuredAt time.Time             `json:"measured_at"`
	Custom     map[string]MetricInfo `json:"custom,omitempty"`
	Rows       []MatchedMetricsRow   `json:"rows"`
}

// MatchedMetricsRow is a row with its key, and what it matched: nil for a
// row that names no creative orc published.
type MatchedMetricsRow struct {
	MetricsRow
	MeasuredAt time.Time `json:"measured_at"`
	Key        string    `json:"key"`
	Match      *RowMatch `json:"match,omitempty"`
}

// RowMatch is the deliverable instance and version a row's name was issued
// for, and the name orc issued.
type RowMatch struct {
	Deliverable string `json:"deliverable"`
	Version     int    `json:"version"`
	Hash        string `json:"hash"`
	Name        string `json:"name"`
}

// Group keys a query can group by, besides any dimension.
const (
	GroupByDeliverable = "deliverable"
	GroupByVersion     = "version"
)

// MetricsQuery selects stored rows and says how to aggregate them.
type MetricsQuery struct {
	// Period selects the rows whose period overlaps it.
	Period Period `json:"period"`

	// Deliverables, when set, keeps the rows matched to these instances;
	// Dimensions the rows with these dimension values.
	Deliverables []string          `json:"deliverables,omitempty"`
	Dimensions   map[string]string `json:"dimensions,omitempty"`

	// GroupBy lists what a group shares: deliverable, version or a
	// dimension. Grouping by deliverable or version leaves out unmatched
	// rows, which the result counts.
	GroupBy []string `json:"group_by,omitempty"`

	// Metrics, when set, limits the metrics returned.
	Metrics []string `json:"metrics,omitempty"`
}

// MetricsResult answers a query. Rows counts the rows it selected;
// Unmatched those of them that name no creative orc published.
type MetricsResult struct {
	Groups    []MetricsGroup `json:"groups"`
	Rows      int            `json:"rows"`
	Unmatched int            `json:"unmatched"`
}

// MetricsGroup is the aggregate of the rows sharing the query's group keys.
// Key holds a value per GroupBy entry; a version is its number, "3".
type MetricsGroup struct {
	Key     map[string]string  `json:"key"`
	Rows    int                `json:"rows"`
	Metrics map[string]float64 `json:"metrics"`
}

func registeredKeeper() (MetricsKeeper, error) {
	if registered == nil {
		return nil, Errorf(CodeNotFound, "the plugin registered no storage")
	}
	keeper, ok := registered.Storage.(MetricsKeeper)
	if !ok {
		return nil, Errorf(CodeNotFound, "the plugin's storage does not keep metrics")
	}

	return keeper, nil
}

type metricsImportResponse struct {
	ID string `json:"id"`
}

//go:wasmexport storage_metrics_import
func storageMetricsImport() int32 {
	return handle(func(rec MetricsRecord) (metricsImportResponse, error) {
		k, err := registeredKeeper()
		if err != nil {
			return metricsImportResponse{}, err
		}

		id, err := k.ImportMetrics(rec)

		return metricsImportResponse{ID: id}, err
	})
}

//go:wasmexport storage_metrics_query
func storageMetricsQuery() int32 {
	return handle(func(q MetricsQuery) (*MetricsResult, error) {
		k, err := registeredKeeper()
		if err != nil {
			return nil, err
		}

		res, err := k.QueryMetrics(q)
		if res != nil && res.Groups == nil {
			res.Groups = []MetricsGroup{}
		}

		return res, err
	})
}
