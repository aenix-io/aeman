package sales

// The Pipedrive report: what the pipeline tab draws. The deal, stage and
// pipeline inputs are Pipedrive's own fields, trimmed to what the report
// reads; BuildReport (pipeline.go) derives the rest, pure.

// PDPipeline is a Pipedrive pipeline.
type PDPipeline struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// PDStage is a Pipedrive stage.
type PDStage struct {
	ID          int64   `json:"id"`
	PipelineID  int64   `json:"pipeline_id"`
	Name        string  `json:"name"`
	Order       int     `json:"order_nr"`
	Probability float64 `json:"deal_probability"` // 0–100
}

// PDDeal is a Pipedrive deal. Times are Pipedrive's "YYYY-MM-DD HH:MM:SS"
// in UTC, the expected close date a plain day; empty when unset.
type PDDeal struct {
	ID                int64    `json:"id"`
	Title             string   `json:"title"`
	Value             float64  `json:"value"`
	Currency          string   `json:"currency"`
	Status            string   `json:"status"` // open, won, lost, deleted
	PipelineID        int64    `json:"pipeline_id"`
	StageID           int64    `json:"stage_id"`
	Probability       *float64 `json:"probability"` // 0–100; nil: the stage's
	AddTime           string   `json:"add_time"`
	StageChangeTime   string   `json:"stage_change_time"`
	WonTime           string   `json:"won_time"`
	LostTime          string   `json:"lost_time"`
	ExpectedCloseDate string   `json:"expected_close_date"`
	LostReason        string   `json:"lost_reason"`
	OrgID             int64    `json:"org_id"`
	OrgName           string   `json:"org_name"`
	OwnerName         string   `json:"owner_name"`
}

// ReportTotals are the headline numbers.
type ReportTotals struct {
	OpenValue       float64  `json:"open_value"`
	OpenCount       int      `json:"open_count"`
	WeightedValue   float64  `json:"weighted_value"`
	OpenValue30dAgo float64  `json:"open_value_30d_ago"`
	New30dValue     float64  `json:"new_30d_value"`
	New30dCount     int      `json:"new_30d_count"`
	NewPrev30dValue float64  `json:"new_prev_30d_value"`
	NewPrev30dCount int      `json:"new_prev_30d_count"`
	Won30dValue     float64  `json:"won_30d_value"`
	Won30dCount     int      `json:"won_30d_count"`
	Lost30dValue    float64  `json:"lost_30d_value"`
	Lost30dCount    int      `json:"lost_30d_count"`
	WinRate90d      *float64 `json:"win_rate_90d"` // 0–1; nil when nothing closed
	AvgDaysToWin    *float64 `json:"avg_days_to_win"`
	OverdueCount    int      `json:"overdue_count"`
	OverdueValue    float64  `json:"overdue_value"`
}

// ReportStage is one stage of a pipeline with its open deals.
type ReportStage struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Probability float64 `json:"probability"`
	Count       int     `json:"count"`
	Value       float64 `json:"value"`
	Weighted    float64 `json:"weighted"`
}

// ReportPipeline is one pipeline, its stages in order.
type ReportPipeline struct {
	ID        int64         `json:"id"`
	Name      string        `json:"name"`
	OpenValue float64       `json:"open_value"`
	OpenCount int           `json:"open_count"`
	Stages    []ReportStage `json:"stages"`
}

// ReportWeek is the pipeline created in one week (Monday first).
type ReportWeek struct {
	WeekStart string  `json:"week_start"`
	Count     int     `json:"count"`
	Value     float64 `json:"value"`
}

// ReportMonth is what was won and lost in one month ("2026-11").
type ReportMonth struct {
	Month     string  `json:"month"`
	WonValue  float64 `json:"won_value"`
	WonCount  int     `json:"won_count"`
	LostValue float64 `json:"lost_value"`
	LostCount int     `json:"lost_count"`
}

// ReportForecast is the open pipeline expected to close in one bucket: a
// month ("2026-12"), or "overdue", "later", "undated".
type ReportForecast struct {
	Bucket   string  `json:"bucket"`
	Count    int     `json:"count"`
	Value    float64 `json:"value"`
	Weighted float64 `json:"weighted"`
}

// ReportDeal is one deal in a list.
type ReportDeal struct {
	ID         int64   `json:"id"`
	Title      string  `json:"title"`
	Org        string  `json:"org,omitempty"`
	Pipeline   string  `json:"pipeline,omitempty"`
	Stage      string  `json:"stage,omitempty"`
	Status     string  `json:"status"`
	Value      float64 `json:"value"`
	At         string  `json:"at,omitempty"` // the moment the list is about
	LostReason string  `json:"lost_reason,omitempty"`
	URL        string  `json:"url,omitempty"`
	CompanyID  string  `json:"company_id,omitempty"` // when it came from this module
}

// Report is the pipeline tab.
type Report struct {
	GeneratedAt string           `json:"generated_at"`
	Currency    string           `json:"currency"`
	Totals      ReportTotals     `json:"totals"`
	Pipelines   []ReportPipeline `json:"pipelines"`
	Weekly      []ReportWeek     `json:"weekly_new"`
	Monthly     []ReportMonth    `json:"monthly"`
	Forecast    []ReportForecast `json:"forecast"`
	Moved       []ReportDeal     `json:"moved"`
	LostRecent  []ReportDeal     `json:"lost_recent"`
	Overdue     []ReportDeal     `json:"overdue"`
	FromSales   []ReportDeal     `json:"from_sales"`
	// UnknownCurrencies are the currencies counted at par for want of a rate.
	UnknownCurrencies []string `json:"unknown_currencies,omitempty"`
}
