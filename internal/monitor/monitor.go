package monitor

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxHistoryPoints = 720

type Point struct {
	Timestamp             time.Time `json:"timestamp"`
	InFlight              int64     `json:"in_flight"`
	RequestsPerMinute     float64   `json:"requests_per_minute"`
	SuccessRate           float64   `json:"success_rate"`
	AverageLatencyMS      float64   `json:"average_latency_ms"`
	HostCPUPercent        float64   `json:"host_cpu_percent"`
	HostMemoryUsedPercent float64   `json:"host_memory_used_percent"`
	HeapAllocBytes        uint64    `json:"heap_alloc_bytes"`
	ProcessRSSBytes       uint64    `json:"process_rss_bytes"`
}

type Snapshot struct {
	StartedAt                time.Time `json:"started_at"`
	UptimeSeconds            int64     `json:"uptime_seconds"`
	InFlight                 int64     `json:"in_flight"`
	TotalRequests            int64     `json:"total_requests"`
	TotalSuccess             int64     `json:"total_success"`
	TotalFailed              int64     `json:"total_failed"`
	RequestsPerMinute        float64   `json:"requests_per_minute"`
	SuccessRate              float64   `json:"success_rate"`
	AverageLatencyMS         float64   `json:"average_latency_ms"`
	HostMetricsAvailable     bool      `json:"host_metrics_available"`
	HostCPUPercent           float64   `json:"host_cpu_percent"`
	HostMemoryTotalBytes     uint64    `json:"host_memory_total_bytes"`
	HostMemoryAvailableBytes uint64    `json:"host_memory_available_bytes"`
	HostMemoryUsedPercent    float64   `json:"host_memory_used_percent"`
	LoadAverage1             float64   `json:"load_average_1"`
	LoadAverage5             float64   `json:"load_average_5"`
	LoadAverage15            float64   `json:"load_average_15"`
	ProcessRSSBytes          uint64    `json:"process_rss_bytes"`
	HeapAllocBytes           uint64    `json:"heap_alloc_bytes"`
	HeapSysBytes             uint64    `json:"heap_sys_bytes"`
	RuntimeSysBytes          uint64    `json:"runtime_sys_bytes"`
	NextGCBytes              uint64    `json:"next_gc_bytes"`
	NumGC                    uint32    `json:"num_gc"`
	Goroutines               int       `json:"goroutines"`
	GoVersion                string    `json:"go_version"`
	CPUCount                 int       `json:"cpu_count"`
	History                  []Point   `json:"history"`
}

type Collector struct {
	startedAt time.Time
	inFlight  atomic.Int64
	total     atomic.Int64
	success   atomic.Int64
	failed    atomic.Int64
	latencyMS atomic.Int64

	mu            sync.RWMutex
	history       []Point
	latest        Point
	latestRuntime runtimeMetrics
	lastTotal     int64
	lastSuccess   int64
	lastLatencyMS int64
	lastSampledAt time.Time
	previousCPU   cpuCounters
}

type runtimeMetrics struct {
	hostMetricsAvailable     bool
	hostCPUPercent           float64
	hostMemoryTotalBytes     uint64
	hostMemoryAvailableBytes uint64
	hostMemoryUsedPercent    float64
	loadAverage1             float64
	loadAverage5             float64
	loadAverage15            float64
	processRSSBytes          uint64
	heapAllocBytes           uint64
	heapSysBytes             uint64
	runtimeSysBytes          uint64
	nextGCBytes              uint64
	numGC                    uint32
}

type cpuCounters struct {
	total uint64
	idle  uint64
	valid bool
}

func New() *Collector {
	now := time.Now().UTC()
	return &Collector{startedAt: now, lastSampledAt: now, history: make([]Point, 0, maxHistoryPoints)}
}

func (c *Collector) Start(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	c.sample(time.Now().UTC())
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case now := <-ticker.C:
				c.sample(now.UTC())
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (c *Collector) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isInferencePath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		started := time.Now()
		c.inFlight.Add(1)
		writer := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			c.inFlight.Add(-1)
			c.total.Add(1)
			if writer.status >= http.StatusBadRequest {
				c.failed.Add(1)
			} else {
				c.success.Add(1)
			}
			c.latencyMS.Add(time.Since(started).Milliseconds())
		}()
		next.ServeHTTP(writer, r)
	})
}

func (c *Collector) Snapshot() Snapshot {
	c.mu.RLock()
	// Start with a non-nil slice so an empty history is encoded as [] instead
	// of null. The admin UI polls this payload while the collector starts.
	history := append(make([]Point, 0, len(c.history)), c.history...)
	latest := c.latest
	metrics := c.latestRuntime
	c.mu.RUnlock()
	return Snapshot{
		StartedAt:                c.startedAt,
		UptimeSeconds:            int64(time.Since(c.startedAt).Seconds()),
		InFlight:                 c.inFlight.Load(),
		TotalRequests:            c.total.Load(),
		TotalSuccess:             c.success.Load(),
		TotalFailed:              c.failed.Load(),
		RequestsPerMinute:        latest.RequestsPerMinute,
		SuccessRate:              latest.SuccessRate,
		AverageLatencyMS:         latest.AverageLatencyMS,
		HostMetricsAvailable:     metrics.hostMetricsAvailable,
		HostCPUPercent:           metrics.hostCPUPercent,
		HostMemoryTotalBytes:     metrics.hostMemoryTotalBytes,
		HostMemoryAvailableBytes: metrics.hostMemoryAvailableBytes,
		HostMemoryUsedPercent:    metrics.hostMemoryUsedPercent,
		LoadAverage1:             metrics.loadAverage1,
		LoadAverage5:             metrics.loadAverage5,
		LoadAverage15:            metrics.loadAverage15,
		ProcessRSSBytes:          metrics.processRSSBytes,
		HeapAllocBytes:           metrics.heapAllocBytes,
		HeapSysBytes:             metrics.heapSysBytes,
		RuntimeSysBytes:          metrics.runtimeSysBytes,
		NextGCBytes:              metrics.nextGCBytes,
		NumGC:                    metrics.numGC,
		Goroutines:               runtime.NumGoroutine(),
		GoVersion:                runtime.Version(),
		CPUCount:                 runtime.NumCPU(),
		History:                  history,
	}
}

func (c *Collector) sample(now time.Time) {
	total := c.total.Load()
	success := c.success.Load()
	latency := c.latencyMS.Load()
	runtimeSnapshot, currentCPU := readRuntimeMetrics(c.previousCPU)

	c.mu.Lock()
	elapsed := now.Sub(c.lastSampledAt).Seconds()
	if elapsed <= 0 {
		elapsed = 1
	}
	deltaTotal := total - c.lastTotal
	deltaSuccess := success - c.lastSuccess
	deltaLatency := latency - c.lastLatencyMS
	successRate := 100.0
	averageLatency := 0.0
	if deltaTotal > 0 {
		successRate = float64(deltaSuccess) * 100 / float64(deltaTotal)
		averageLatency = float64(deltaLatency) / float64(deltaTotal)
	}
	point := Point{
		Timestamp:             now,
		InFlight:              c.inFlight.Load(),
		RequestsPerMinute:     float64(deltaTotal) * 60 / elapsed,
		SuccessRate:           successRate,
		AverageLatencyMS:      averageLatency,
		HostCPUPercent:        runtimeSnapshot.hostCPUPercent,
		HostMemoryUsedPercent: runtimeSnapshot.hostMemoryUsedPercent,
		HeapAllocBytes:        runtimeSnapshot.heapAllocBytes,
		ProcessRSSBytes:       runtimeSnapshot.processRSSBytes,
	}
	c.history = append(c.history, point)
	if len(c.history) > maxHistoryPoints {
		copy(c.history, c.history[len(c.history)-maxHistoryPoints:])
		c.history = c.history[:maxHistoryPoints]
	}
	c.latest = point
	c.latestRuntime = runtimeSnapshot
	c.lastTotal = total
	c.lastSuccess = success
	c.lastLatencyMS = latency
	c.lastSampledAt = now
	if currentCPU.valid {
		c.previousCPU = currentCPU
	}
	c.mu.Unlock()
}

func isInferencePath(path string) bool {
	return strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/api/public/images/")
}

type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(status int) {
	if status >= 100 && status < 200 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func readRuntimeMetrics(previous cpuCounters) (runtimeMetrics, cpuCounters) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	result := runtimeMetrics{
		heapAllocBytes:  mem.HeapAlloc,
		heapSysBytes:    mem.HeapSys,
		runtimeSysBytes: mem.Sys,
		nextGCBytes:     mem.NextGC,
		numGC:           mem.NumGC,
	}

	if body, err := os.ReadFile("/proc/meminfo"); err == nil {
		total, available, ok := parseMemInfo(string(body))
		if ok {
			result.hostMetricsAvailable = true
			result.hostMemoryTotalBytes = total
			result.hostMemoryAvailableBytes = available
			result.hostMemoryUsedPercent = float64(total-available) * 100 / float64(total)
		}
	}
	if body, err := os.ReadFile("/proc/self/statm"); err == nil {
		fields := strings.Fields(string(body))
		if len(fields) >= 2 {
			if pages, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
				result.processRSSBytes = pages * uint64(os.Getpagesize())
			}
		}
	}
	current := cpuCounters{}
	if body, err := os.ReadFile("/proc/stat"); err == nil {
		current = parseCPUStat(string(body))
		if current.valid && previous.valid && current.total > previous.total {
			totalDelta := current.total - previous.total
			idleDelta := current.idle - previous.idle
			result.hostCPUPercent = float64(totalDelta-idleDelta) * 100 / float64(totalDelta)
		}
	}
	if body, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(body))
		if len(fields) >= 3 {
			result.loadAverage1, _ = strconv.ParseFloat(fields[0], 64)
			result.loadAverage5, _ = strconv.ParseFloat(fields[1], 64)
			result.loadAverage15, _ = strconv.ParseFloat(fields[2], 64)
		}
	}
	return result, current
}

func parseMemInfo(body string) (totalBytes, availableBytes uint64, ok bool) {
	values := map[string]uint64{}
	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err == nil {
			values[strings.TrimSuffix(fields[0], ":")] = value * 1024
		}
	}
	totalBytes = values["MemTotal"]
	availableBytes = values["MemAvailable"]
	if availableBytes == 0 {
		availableBytes = values["MemFree"] + values["Buffers"] + values["Cached"]
	}
	if availableBytes > totalBytes {
		availableBytes = totalBytes
	}
	return totalBytes, availableBytes, totalBytes > 0
}

func parseCPUStat(body string) cpuCounters {
	line, _, _ := strings.Cut(body, "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuCounters{}
	}
	values := make([]uint64, 0, len(fields)-1)
	for _, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuCounters{}
		}
		values = append(values, value)
	}
	var total uint64
	for _, value := range values {
		total += value
	}
	idle := values[3]
	if len(values) > 4 {
		idle += values[4]
	}
	return cpuCounters{total: total, idle: idle, valid: total > 0}
}
