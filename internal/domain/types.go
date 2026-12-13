package domain

import "time"

type User struct {
	OrganizationID     string              `json:"organization_id,omitempty"`
	Organization       *OrganizationMember `json:"organization,omitempty"`
	MustChangePassword bool                `json:"must_change_password,omitempty"`
	ID                 string              `json:"id"`
	Email              string              `json:"email"`
	Name               string              `json:"name"`
	Note               string              `json:"note,omitempty"`
	Role               string              `json:"role"`
	Status             string              `json:"status"`
	BalanceMicrousd    int64               `json:"balance_microusd"`
	CreatedAt          time.Time           `json:"created_at"`
}

type WalletAdjustment struct {
	ID                   string    `json:"id"`
	UserID               string    `json:"user_id"`
	UserEmail            string    `json:"user_email"`
	UserName             string    `json:"user_name"`
	Kind                 string    `json:"kind"`
	AmountMicrousd       int64     `json:"amount_microusd"`
	BalanceAfterMicrousd int64     `json:"balance_after_microusd"`
	Note                 string    `json:"note"`
	CreatedByEmail       string    `json:"created_by_email"`
	CreatedByName        string    `json:"created_by_name"`
	CreatedAt            time.Time `json:"created_at"`
}

type APIKey struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Prefix          string     `json:"prefix"`
	Suffix          string     `json:"suffix"`
	Status          string     `json:"status"`
	RPMLimit        int        `json:"rpm_limit"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	SecretAvailable bool       `json:"secret_available"`
}

type SingleUseImageKey struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Prefix          string     `json:"prefix"`
	Suffix          string     `json:"suffix"`
	KeyStatus       string     `json:"key_status"`
	State           string     `json:"state"`
	OrderReference  string     `json:"order_reference"`
	Model           string     `json:"model"`
	ImageSize       string     `json:"image_size"`
	Quality         string     `json:"quality"`
	ImageCount      int        `json:"image_count"`
	OutputFormat    string     `json:"output_format"`
	MaxCostMicrousd int64      `json:"max_cost_microusd"`
	RequestID       *string    `json:"request_id,omitempty"`
	RequestStatus   *string    `json:"request_status,omitempty"`
	ErrorCode       *string    `json:"error_code,omitempty"`
	CostMicrousd    int64      `json:"cost_microusd"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	ConsumedAt      *time.Time `json:"consumed_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	SecretAvailable bool       `json:"secret_available"`
}

type ModelPrice struct {
	ID                                       string    `json:"id"`
	Model                                    string    `json:"model"`
	PriceType                                string    `json:"price_type"`
	InputPerMillionMicrousd                  int64     `json:"input_per_million_microusd"`
	CachedInputPerMillionMicrousd            int64     `json:"cached_input_per_million_microusd"`
	OutputPerMillionMicrousd                 int64     `json:"output_per_million_microusd"`
	LongContextThresholdTokens               int64     `json:"long_context_threshold_tokens"`
	LongContextInputPerMillionMicrousd       int64     `json:"long_context_input_per_million_microusd"`
	LongContextCachedInputPerMillionMicrousd int64     `json:"long_context_cached_input_per_million_microusd"`
	LongContextOutputPerMillionMicrousd      int64     `json:"long_context_output_per_million_microusd"`
	ImagePerUnitMicrousd                     int64     `json:"image_per_unit_microusd"`
	ImageSize                                string    `json:"image_size"`
	ImageQuality                             string    `json:"image_quality"`
	MultiplierPPM                            int64     `json:"multiplier_ppm"`
	Active                                   bool      `json:"active"`
	CreatedAt                                time.Time `json:"created_at"`
}

type UserPriceOverride struct {
	ID            string    `json:"id"`
	UserID        string    `json:"user_id"`
	UserEmail     string    `json:"user_email"`
	UserName      string    `json:"user_name"`
	Model         string    `json:"model"`
	PriceType     string    `json:"price_type"`
	ImageSize     string    `json:"image_size"`
	ImageQuality  string    `json:"image_quality"`
	MultiplierPPM int64     `json:"multiplier_ppm"`
	Active        bool      `json:"active"`
	CreatedAt     time.Time `json:"created_at"`
}

// EffectivePriceMultiplier is the multiplier a user will actually be billed
// with for one active model price or image SKU.
type EffectivePriceMultiplier struct {
	Model         string `json:"model"`
	PriceType     string `json:"price_type"`
	ImageSize     string `json:"image_size"`
	ImageQuality  string `json:"image_quality"`
	MultiplierPPM int64  `json:"multiplier_ppm"`
	Source        string `json:"source"`
}

type Usage struct {
	InputTokens       int64 `json:"input_tokens"`
	CachedInputTokens int64 `json:"cached_input_tokens"`
	OutputTokens      int64 `json:"output_tokens"`
}

type RequestSettlement struct {
	Usage             Usage
	TextCostMicrousd  int64
	ImageCostMicrousd int64
	ImageCount        int64
	BillingSource     string
}

type RequestRecord struct {
	OrganizationID      string     `json:"organization_id,omitempty"`
	ID                  string     `json:"id"`
	UserID              string     `json:"user_id"`
	UserEmail           string     `json:"user_email,omitempty"`
	UserName            string     `json:"user_name,omitempty"`
	APIKeyID            string     `json:"api_key_id"`
	APIKeyName          string     `json:"api_key_name,omitempty"`
	UpstreamChannelID   string     `json:"upstream_channel_id,omitempty"`
	UpstreamChannelName string     `json:"upstream_channel_name,omitempty"`
	Model               string     `json:"model"`
	Endpoint            string     `json:"endpoint"`
	Status              string     `json:"status"`
	InputTokens         int64      `json:"input_tokens"`
	CachedInputTokens   int64      `json:"cached_input_tokens"`
	OutputTokens        int64      `json:"output_tokens"`
	ReservedMicrousd    int64      `json:"reserved_microusd"`
	CostMicrousd        int64      `json:"cost_microusd"`
	TextCostMicrousd    int64      `json:"text_cost_microusd"`
	ImageCostMicrousd   int64      `json:"image_cost_microusd"`
	ImageCount          int64      `json:"image_count"`
	BillingSource       string     `json:"billing_source"`
	LatencyMS           int64      `json:"latency_ms"`
	UpstreamRequestID   string     `json:"upstream_request_id,omitempty"`
	ErrorCode           string     `json:"error_code,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	FinishedAt          *time.Time `json:"finished_at,omitempty"`
}

type APICallLog struct {
	ID                string           `json:"id"`
	UserID            string           `json:"user_id,omitempty"`
	UserEmail         string           `json:"user_email,omitempty"`
	UserName          string           `json:"user_name,omitempty"`
	APIKeyID          string           `json:"api_key_id,omitempty"`
	APIKeyName        string           `json:"api_key_name,omitempty"`
	RequestID         string           `json:"request_id,omitempty"`
	Method            string           `json:"method"`
	Endpoint          string           `json:"endpoint"`
	Model             string           `json:"model,omitempty"`
	Status            string           `json:"status"`
	HTTPStatus        int              `json:"http_status"`
	ErrorCode         string           `json:"error_code,omitempty"`
	LatencyMS         int64            `json:"latency_ms"`
	RequestBody       string           `json:"request_body,omitempty"`
	ResponseBody      string           `json:"response_body,omitempty"`
	RequestTruncated  bool             `json:"request_truncated,omitempty"`
	ResponseTruncated bool             `json:"response_truncated,omitempty"`
	Diagnostics       *CallDiagnostics `json:"diagnostics,omitempty"`
	CreatedAt         time.Time        `json:"created_at"`
}

// CallDiagnostics contains accounting evidence, never prompts, credentials or image data.
// It is stored separately from the size-limited request/response body previews.
type CallDiagnostics struct {
	Version           int    `json:"version"`
	Protocol          string `json:"protocol"`
	UpstreamRequestID string `json:"upstream_request_id,omitempty"`
	LastEvent         string `json:"last_event,omitempty"`
	TerminalEvent     string `json:"terminal_event,omitempty"`
	Complete          bool   `json:"complete"`
	Usage             Usage  `json:"usage"`
	UsageFound        bool   `json:"usage_found"`
	UsageFinal        bool   `json:"usage_final"`
	ImageCount        int64  `json:"image_count"`
	TransportError    string `json:"transport_error,omitempty"`
	ObservationError  string `json:"observation_error,omitempty"`
	SettlementStatus  string `json:"settlement_status"`
	SettlementError   string `json:"settlement_error,omitempty"`
	DatabaseError     string `json:"database_error,omitempty"`
	RecoveryError     string `json:"recovery_error,omitempty"`
}

type Dashboard struct {
	BalanceMicrousd   int64             `json:"balance_microusd"`
	ReservedMicrousd  int64             `json:"reserved_microusd"`
	ReconcileMicrousd int64             `json:"reconcile_microusd"`
	TodayMicrousd     int64             `json:"today_microusd"`
	TodayTokens       int64             `json:"today_tokens"`
	TotalTokens       int64             `json:"total_tokens"`
	MonthRequests     int64             `json:"month_requests"`
	SuccessRate       float64           `json:"success_rate"`
	Series            []DailyUsage      `json:"series"`
	Recent            []RequestRecord   `json:"recent"`
	OpenAIHealthy     bool              `json:"openai_healthy"`
	OpenAIReady       bool              `json:"openai_ready"`
	GlobalTokenStats  *GlobalTokenStats `json:"global_token_stats,omitempty"`
}

type GlobalTokenStats struct {
	TodayInputTokens           int64     `json:"today_input_tokens"`
	TodayCachedInputTokens     int64     `json:"today_cached_input_tokens"`
	TodayOutputTokens          int64     `json:"today_output_tokens"`
	TodayTokens                int64     `json:"today_tokens"`
	TodayOfficialCostMicrousd  int64     `json:"today_official_cost_microusd"`
	TodayBilledMicrousd        int64     `json:"today_billed_microusd"`
	TotalInputTokens           int64     `json:"total_input_tokens"`
	TotalCachedInputTokens     int64     `json:"total_cached_input_tokens"`
	TotalOutputTokens          int64     `json:"total_output_tokens"`
	TotalTokens                int64     `json:"total_tokens"`
	TotalOfficialCostMicrousd  int64     `json:"total_official_cost_microusd"`
	TotalBilledMicrousd        int64     `json:"total_billed_microusd"`
	UsersWithUsage             int64     `json:"users_with_usage"`
	CompletedRequestsWithUsage int64     `json:"completed_requests_with_usage"`
	GeneratedAt                time.Time `json:"generated_at"`
}

// PublicTokenStatsAdjustment contains presentation-only values that are added
// to the anonymous statistics shown on the public homepage. Administrative
// dashboards and billing reports never use these values.
type PublicTokenStatsAdjustment struct {
	TotalTokens                int64     `json:"total_tokens"`
	TodayTokens                int64     `json:"today_tokens"`
	OfficialCostMicrousd       int64     `json:"official_cost_microusd"`
	UsersWithUsage             int64     `json:"users_with_usage"`
	CompletedRequestsWithUsage int64     `json:"completed_requests_with_usage"`
	UpdatedAt                  time.Time `json:"updated_at"`
}

type DailyUsage struct {
	Day          string `json:"day"`
	Requests     int64  `json:"requests"`
	CostMicrousd int64  `json:"cost_microusd"`
}
