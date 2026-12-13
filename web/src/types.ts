export type User = {
	organization_id?: string
	organization?: OrganizationMember
	must_change_password?: boolean
  id: string
  email: string
  name: string
  note?: string
  role: 'user' | 'admin'
  status: 'active' | 'disabled'
  balance_microusd: number
  created_at: string
}

export type Organization = {
 id: string; name: string; contact: string; status: 'active' | 'disabled'; balance_microusd: number
 multiplier_ppm: number | null; model_allowlist: string[]; created_at: string
}
export type OrganizationMember = {
 organization_id: string; organization_name: string; organization_status: 'active' | 'disabled'; user_id: string
 name: string; email: string; role: 'admin' | 'employee'; status: 'active' | 'disabled'
 spending_limit_microusd: number; spent_microusd: number; reserved_microusd: number; available_microusd: number
 model_allowlist: string[]; organization_models: string[]; note: string; must_change_password: boolean
}

export type WalletAdjustment = {
  id: string
  user_id: string
  user_email: string
  user_name: string
  kind: 'credit' | 'debit'
  amount_microusd: number
  balance_after_microusd: number
  note: string
  created_by_email: string
  created_by_name: string
  created_at: string
}

export type Invitation = {
  id: string
  code: string
  note: string
  max_uses: number
  used_count: number
  expires_at?: string
  created_by: string
  created_at: string
}

export type APIKey = {
  id: string
  name: string
  prefix: string
  suffix: string
  status: 'active' | 'revoked'
  rpm_limit: number
  last_used_at?: string
  expires_at?: string
  created_at: string
  secret_available: boolean
}

export type SingleUseImageKey = {
  id: string
  name: string
  prefix: string
  suffix: string
  key_status: 'active' | 'revoked'
  state: 'unused' | 'processing' | 'consumed' | 'reconcile' | 'revoked'
  order_reference: string
	model: string
	image_size: string
	quality: string
	image_count: number
	output_format: string
  max_cost_microusd: number
  request_id?: string
  request_status?: RequestRecord['status']
  error_code?: string
  cost_microusd: number
  expires_at?: string
  consumed_at?: string
  created_at: string
  secret_available: boolean
}

export type RequestRecord = {
	organization_id?: string
  id: string
  user_id: string
  user_email?: string
  user_name?: string
  api_key_id: string
  api_key_name?: string
  upstream_channel_id?: string
  upstream_channel_name?: string
  upstream_request_id?: string
  model: string
  endpoint: string
  status: 'reserved' | 'completed' | 'failed' | 'reconcile'
  input_tokens: number
  cached_input_tokens: number
  output_tokens: number
  reserved_microusd: number
  cost_microusd: number
	text_cost_microusd: number
	image_cost_microusd: number
	image_count: number
	billing_source: 'legacy' | 'pending' | 'no_charge' | 'token_usage' | 'token_and_image' | 'image_only' | 'fixed_image' | 'image_token_usage' | 'image_token_estimate' | 'manual'
  latency_ms: number
  error_code?: string
  created_at: string
}

export type CallDiagnostics = {
  version: number
  protocol: string
  upstream_request_id?: string
  last_event?: string
  terminal_event?: string
  complete: boolean
  usage: { input_tokens: number; cached_input_tokens: number; output_tokens: number }
  usage_found: boolean
  usage_final: boolean
  image_count: number
  transport_error?: string
  observation_error?: string
  settlement_status: string
  settlement_error?: string
  database_error?: string
  recovery_error?: string
}

export type APICallLog = {
  id: string
  user_id?: string
  user_email?: string
  user_name?: string
  api_key_id?: string
  api_key_name?: string
  request_id?: string
  method: string
  endpoint: string
  model?: string
  status: 'success' | 'failed'
  http_status: number
  error_code?: string
  latency_ms: number
  request_body?: string
  response_body?: string
  request_truncated?: boolean
  response_truncated?: boolean
  diagnostics?: CallDiagnostics | null
  created_at: string
}

export type RequestReviewDetail = {
  request: RequestRecord
  single_use_image_key: boolean
  wallet_balance_microusd: number
  channel_name: string
  call_log: APICallLog | null
  history: AuditLog[]
}

export type ReconciliationInput = {
  action: 'refund' | 'settle' | 'note'
  note: string
  settlement?: {
    usage: { input_tokens: number; cached_input_tokens: number; output_tokens: number } | null
    text_cost_microusd: number
    image_cost_microusd: number
    image_count: number
  }
}

export type ReconciliationResult = {
  request_id: string
  status: RequestRecord['status']
  cost_microusd: number
  balance_delta_microusd: number
  balance_microusd: number
}

export type BatchReviewSelection = { request_ids?: string[]; user_id?: string }
export type BatchReviewPreview = {
  items: Array<{ request: RequestRecord; single_use_image_key: boolean; wallet_balance_microusd: number }>
  total_count: number
  excluded_image_count: number
  missing_request_ids: string[]
}
export type BatchReconciliationInput = {
  user_id?: string
  action: ReconciliationInput['action']
  note: string
  items: Array<{ request_id: string; settlement?: ReconciliationInput['settlement'] }>
}
export type BatchReconciliationResult = {
  batch_id: string
  succeeded: number
  failed: number
  items: Array<{ request_id: string; success: boolean; result?: ReconciliationResult; code?: string; message?: string }>
}

export type DailyUsage = {
  day: string
  requests: number
  cost_microusd: number
}

export type Dashboard = {
  balance_microusd: number
  reserved_microusd: number
  reconcile_microusd: number
  today_microusd: number
  today_tokens: number
  total_tokens: number
  month_requests: number
  success_rate: number
  series: DailyUsage[] | null
  recent: RequestRecord[] | null
  openai_healthy: boolean
  openai_ready: boolean
  global_token_stats?: GlobalTokenStats
}

export type GlobalTokenStats = {
  today_input_tokens: number
  today_cached_input_tokens: number
  today_output_tokens: number
  today_tokens: number
  today_official_cost_microusd: number
  today_billed_microusd: number
  total_input_tokens: number
  total_cached_input_tokens: number
  total_output_tokens: number
  total_tokens: number
  total_official_cost_microusd: number
  total_billed_microusd: number
  users_with_usage: number
  completed_requests_with_usage: number
  generated_at: string
}

export type PublicTokenStats = Pick<GlobalTokenStats,
  'today_tokens' |
  'total_tokens' |
  'total_official_cost_microusd' |
  'users_with_usage' |
  'completed_requests_with_usage' |
  'generated_at'
>

export type PublicTokenStatsAdjustment = {
  total_tokens: number
  today_tokens: number
  official_cost_microusd: number
  users_with_usage: number
  completed_requests_with_usage: number
  updated_at: string
}

export type ModelPrice = {
  id: string
  model: string
	price_type: 'text' | 'image'
  input_per_million_microusd: number
  cached_input_per_million_microusd: number
  output_per_million_microusd: number
  long_context_threshold_tokens: number
  long_context_input_per_million_microusd: number
  long_context_cached_input_per_million_microusd: number
  long_context_output_per_million_microusd: number
  image_per_unit_microusd: number
	image_size: string
	image_quality: string
  multiplier_ppm: number
  active: boolean
  created_at: string
}

export type UserPriceOverride = {
	id: string
	user_id: string
	user_email: string
	user_name: string
	model: string
	price_type: 'text' | 'image'
	image_size: string
	image_quality: string
	multiplier_ppm: number
	active: boolean
	created_at: string
}

export type EffectivePriceMultiplier = {
	model: string
	price_type: 'text' | 'image'
	image_size: string
	image_quality: string
	multiplier_ppm: number
	source: 'platform' | 'user' | 'organization'
}

export type OpenAIChannel = {
	id: string
	name: string
	key_hint: string
  enabled: boolean
  healthy: boolean
  last_checked_at?: string
	base_url: string
	priority: number
	weight: number
	model_allowlist: string[]
	created_at: string
	updated_at: string
}

export type AuditLog = {
  id: string
  actor_user_id?: string
  actor_email: string
  actor_name: string
  action: string
  target_type: string
  target_id: string
  metadata: Record<string, unknown>
  created_at: string
}

export type CursorPagination = {
  page_size: number
  has_more: boolean
  next_cursor?: string
  total_count?: number
  total_pages?: number
}

export type SystemMonitoringPoint = {
  timestamp: string
  in_flight: number
  requests_per_minute: number
  success_rate: number
  average_latency_ms: number
  host_cpu_percent: number
  host_memory_used_percent: number
  heap_alloc_bytes: number
  process_rss_bytes: number
}

export type SystemMonitoring = {
  generated_at: string
  runtime: {
    started_at: string
    uptime_seconds: number
    in_flight: number
    total_requests: number
    total_success: number
    total_failed: number
    requests_per_minute: number
    success_rate: number
    average_latency_ms: number
    host_metrics_available: boolean
    host_cpu_percent: number
    host_memory_total_bytes: number
    host_memory_available_bytes: number
    host_memory_used_percent: number
    load_average_1: number
    load_average_5: number
    load_average_15: number
    process_rss_bytes: number
    heap_alloc_bytes: number
    heap_sys_bytes: number
    runtime_sys_bytes: number
    next_gc_bytes: number
    num_gc: number
    goroutines: number
    go_version: string
    cpu_count: number
    history: SystemMonitoringPoint[]
  }
  database: {
    available: boolean
    traffic_available: boolean
    pool: {
      max_conns: number
      total_conns: number
      acquired_conns: number
      idle_conns: number
      constructing_conns: number
      acquire_count: number
      acquire_duration_ms: number
      empty_acquire_count: number
      canceled_acquire_count: number
    }
  }
  redis: {
    configured: boolean
    available: boolean
    total_conns: number
    idle_conns: number
    pending_requests: number
    hits: number
    misses: number
    timeouts: number
  }
  traffic: {
    window_minutes: number
    requests: number
    success: number
    failed: number
    success_rate: number
    average_latency_ms: number
    p95_latency_ms: number
    reserved_requests: number
    reconcile_requests: number
    enabled_channels: number
    healthy_channels: number
    top_endpoints: Array<{
      endpoint: string
      requests: number
      success_rate: number
      average_latency_ms: number
    }>
  }
  limits: {
    recommended_text_concurrency: number
    recommended_image_concurrency: number
    global_concurrency_limit: number
    per_user_concurrency_limit: number
    max_request_body_bytes: number
  }
  public_stats: PublicTokenStatsAdjustment
}
