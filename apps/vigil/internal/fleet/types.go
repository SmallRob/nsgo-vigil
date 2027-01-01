package fleet

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// ---- 基础模型（与后端 /api/* JSON 对齐） ----

type HostInfo struct {
	Hostname    string  `json:"hostname"`
	Platform    string  `json:"platform"`
	CPUCores    int     `json:"cpu_cores"`
	TotalMemory float64 `json:"total_memory"`
	BootTime    float64 `json:"boot_time"`
}

type HostMeta struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Info HostInfo `json:"info"`
}

type SystemStats struct {
	Ts           float64   `json:"ts"`
	CPUPct       float64   `json:"cpu_pct"`
	MemPct       float64   `json:"mem_pct"`
	MemUsed      float64   `json:"mem_used"`
	MemTotal     float64   `json:"mem_total"`
	SwapPct      float64   `json:"swap_pct"`
	DiskPct      float64   `json:"disk_pct"`
	DiskFree     float64   `json:"disk_free"`
	DiskReadBps  float64   `json:"disk_read_bps"`
	DiskWriteBps float64   `json:"disk_write_bps"`
	NetRecvBps   float64   `json:"net_recv_bps"`
	NetSentBps   float64   `json:"net_sent_bps"`
	Load1        float64   `json:"load1"`
	ProcsTotal   float64   `json:"procs_total"`
	ProcsRunning float64   `json:"procs_running"`
	CommitPct    float64   `json:"commit_pct"`
	CommitTotal  float64   `json:"commit_total"`
	CacheBytes   float64   `json:"cache_bytes"`
	HandleCount  float64   `json:"handle_count"`
	NetConns     float64   `json:"net_conns"`
	UptimeSec    float64   `json:"uptime_sec"`
	CPUCores     []float64 `json:"cpu_cores"`
	TempCPU      *float64  `json:"temp_cpu"`
	CPUFreq      float64   `json:"cpu_freq"`
}

type GaugeInfo struct {
	MemPct       float64 `json:"mem_pct"`
	Level        string  `json:"level"`
	Advice       string  `json:"advice"`
	MemUsed      float64 `json:"mem_used"`
	MemTotal     float64 `json:"mem_total"`
	MemAvailable float64 `json:"mem_available"`
}

type ProcessInfo struct {
	Pid        int     `json:"pid"`
	Name       string  `json:"name"`
	CPUPct     float64 `json:"cpu_pct"`
	MemRss     float64 `json:"mem_rss"`
	Threads    float64 `json:"threads"`
	Handles    float64 `json:"handles"`
	IoReadBps  float64 `json:"io_read_bps"`
	IoWriteBps float64 `json:"io_write_bps"`
	Username   string  `json:"username"`
	ParentName string  `json:"parent_name"`
}

type CurrentApp struct {
	App   string  `json:"app"`
	Key   string  `json:"key"`
	Since float64 `json:"since"`
	Title string  `json:"title"`
}

type AppToday struct {
	AppKey  string  `json:"app_key"`
	AppName string  `json:"app_name"`
	Seconds float64 `json:"seconds"`
}

type AppsInfo struct {
	Current          CurrentApp `json:"current"`
	Today            []AppToday `json:"today"`
	RecentRuntimeSec float64    `json:"recent_runtime_sec"`
}

type PolicyState struct {
	State     string   `json:"state"`
	Reason    string   `json:"reason"`
	NextInSec *float64 `json:"next_in_sec"`
}

type PolicySettings struct {
	DeepThresholdPct      float64 `json:"deep_threshold_pct"`
	PredictThresholdPct   float64 `json:"predict_threshold_pct"`
	EmergencyThresholdPct float64 `json:"emergency_threshold_pct"`
	DeepCooldownMin       int     `json:"deep_cooldown_min"`
	LightCooldownMin      int     `json:"light_cooldown_min"`
	EmergencyCooldownMin  int     `json:"emergency_cooldown_min"`
	AutoGuard             bool    `json:"auto_guard"`
	PredictOnlyWhenBusy   bool    `json:"predict_only_when_busy"`
	BusyRuntimeMin        int     `json:"busy_runtime_min"`
	StandbyPurgeEnabled   bool    `json:"standby_purge_enabled"`
	IntervalSec           float64 `json:"interval_sec"`
}

type PolicyInfo struct {
	Settings PolicySettings `json:"settings"`
	State    PolicyState    `json:"state"`
}

type ManualClean struct {
	Ts        float64 `json:"ts"`
	Action    string  `json:"action"`
	Reclaimed float64 `json:"reclaimed"`
	Count     int     `json:"count"`
}

type LastAction struct {
	Action    string  `json:"action"`
	Level     string  `json:"level"`
	Message   string  `json:"message"`
	Reclaimed float64 `json:"reclaimed"`
	Count     int     `json:"count"`
	Ts        float64 `json:"ts"`
}

type Overview struct {
	Ts              float64       `json:"ts"`
	Host            HostMeta      `json:"host"`
	System          SystemStats   `json:"system"`
	Gauge           GaugeInfo     `json:"gauge"`
	Processes       []ProcessInfo `json:"processes"`
	Apps            AppsInfo      `json:"apps"`
	Policy          PolicyInfo    `json:"policy"`
	LastAction      *LastAction   `json:"last_action"`
	LastManualClean *ManualClean  `json:"last_manual_clean"`
}

type Settings struct {
	HostID                string  `json:"host_id"`
	HostName              string  `json:"host_name"`
	IntervalSec           float64 `json:"interval_sec"`
	ProcTopN              int     `json:"proc_top_n"`
	AppPollSec            float64 `json:"app_poll_sec"`
	DeepThresholdPct      float64 `json:"deep_threshold_pct"`
	PredictThresholdPct   float64 `json:"predict_threshold_pct"`
	EmergencyThresholdPct float64 `json:"emergency_threshold_pct"`
	DeepCooldownMin       int     `json:"deep_cooldown_min"`
	LightCooldownMin      int     `json:"light_cooldown_min"`
	EmergencyCooldownMin  int     `json:"emergency_cooldown_min"`
	AutoGuard             bool    `json:"auto_guard"`
	PredictOnlyWhenBusy   bool    `json:"predict_only_when_busy"`
	BusyRuntimeMin        int     `json:"busy_runtime_min"`
	StandbyPurgeEnabled   bool    `json:"standby_purge_enabled"`
	ProtectedProcesses    string  `json:"protected_processes"`
	CleanupCPUGatePct     float64 `json:"cleanup_cpu_gate_pct"`
	CollectWatchdogSec    int     `json:"collect_watchdog_sec"`
	PortsSnapshot         bool    `json:"ports_snapshot"`
	SampleRetentionDays   int     `json:"sample_retention_days"`
	ProcRetentionHours    int     `json:"proc_retention_hours"`
	EventRetentionDays    int     `json:"event_retention_days"`
	SnapshotEnabled       bool    `json:"snapshot_enabled"`
	SnapshotIntervalSec   int     `json:"snapshot_interval_sec"`
	SnapshotRetentionDays int     `json:"snapshot_retention_days"`
	SnapshotHighCPUPct    float64 `json:"snapshot_high_cpu_pct"`
	SnapshotHighMemPct    float64 `json:"snapshot_high_mem_pct"`
	RemoteMonitorEnabled  bool    `json:"remote_monitor_enabled"`
	RemoteIntervalSec     int     `json:"remote_interval_sec"`
	RemoteTimeoutSec      int     `json:"remote_timeout_sec"`
	RemoteHostsDisabled   string  `json:"remote_hosts_disabled"`
	RemoteEnvFile         string  `json:"remote_env_file"`
	ServerHost            string  `json:"server_host"`
	ServerPort            int     `json:"server_port"`
	AgentToken            string  `json:"agent_token"`
	AdminPassword         string  `json:"admin_password,omitempty"`
	AdminPasswordSet      bool    `json:"admin_password_set"`
}

type EventItem struct {
	Ts     float64 `json:"ts"`
	Level  string  `json:"level"`
	Kind   string  `json:"kind"`
	Title  string  `json:"title"`
	Detail string  `json:"detail"`
	Value  float64 `json:"value"`
}

type PortItem struct {
	Proto string `json:"proto"`
	IP    string `json:"ip"`
	Port  int    `json:"port"`
	Pid   int    `json:"pid"`
	Name  string `json:"name"`
}

type HostRow struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Platform string   `json:"platform"`
	LastSeen float64  `json:"last_seen"`
	Latest   *HostAgg `json:"latest"`
	Kind     string   `json:"kind"`
	Online   bool     `json:"online"`
	Addr     string   `json:"addr"`
	Group    string   `json:"group"`
	Note     string   `json:"note"`
}

type HostAgg struct {
	Ts     float64 `json:"ts"`
	MemPct float64 `json:"mem_pct"`
	CPUPct float64 `json:"cpu_pct"`
}

type HostsResp struct {
	Hosts   []HostRow `json:"hosts"`
	Current string    `json:"current"`
}

// RemoteHost is one Linux server monitored over SSH (shared remote.env).
type RemoteHost struct {
	ID        string   `json:"id"`
	ShortID   string   `json:"short_id"`
	Name      string   `json:"name"`
	Host      string   `json:"host"`
	Port      int      `json:"port"`
	User      string   `json:"user"`
	Group     string   `json:"group"`
	Note      string   `json:"note"`
	Enabled   bool     `json:"enabled"`
	Online    bool     `json:"online"`
	InFlight  bool     `json:"in_flight"`
	LastSeen  float64  `json:"last_seen"`
	LastOkTs  float64  `json:"last_ok_ts"`
	LatencyMs *int     `json:"latency_ms"`
	LastError string   `json:"last_error"`
	Platform  string   `json:"platform"`
	Latest    *HostAgg `json:"latest"`
}

type RemoteHostsResp struct {
	Available   bool         `json:"available"`
	Error       string       `json:"error"`
	EnvFile     string       `json:"env_file"`
	Enabled     bool         `json:"enabled"`
	IntervalSec int          `json:"interval_sec"`
	TimeoutSec  int          `json:"timeout_sec"`
	Problems    []string     `json:"problems"`
	Hosts       []RemoteHost `json:"hosts"`
	Count       int          `json:"count"`
	Online      int          `json:"online"`
}

type SeriesResp struct {
	Metric string      `json:"metric"`
	Label  string      `json:"label"`
	Window string      `json:"window"`
	Points [][]float64 `json:"points"`
	Count  int         `json:"count"`
}

type SSEPayload struct {
	Ts         float64       `json:"ts"`
	System     SystemStats   `json:"system"`
	Processes  []ProcessInfo `json:"processes"`
	Policy     PolicyState   `json:"policy"`
	LastAction *LastAction   `json:"last_action"`
}

// ---- 实时监控 ----

type RealtimePoint struct {
	Ts           float64   `json:"ts"`
	CPUPct       float64   `json:"cpu_pct"`
	MemPct       float64   `json:"mem_pct"`
	DiskReadBps  float64   `json:"disk_read_bps"`
	DiskWriteBps float64   `json:"disk_write_bps"`
	NetRecvBps   float64   `json:"net_recv_bps"`
	NetSentBps   float64   `json:"net_sent_bps"`
	CPUCores     []float64 `json:"cpu_cores"`
	TempCPU      *float64  `json:"temp_cpu"`
	CPUFreq      float64   `json:"cpu_freq"`
}

type RealtimeResp struct {
	Ts        float64         `json:"ts"`
	Seconds   int             `json:"seconds"`
	Points    []RealtimePoint `json:"points"`
	System    SystemStats     `json:"system"`
	Processes []ProcessInfo   `json:"processes"`
}

// ---- 趋势回溯 / 快照 ----

type MinuteStat struct {
	Ts        float64 `json:"ts"`
	CPUAvg    float64 `json:"cpu_avg"`
	CPUMax    float64 `json:"cpu_max"`
	MemAvg    float64 `json:"mem_avg"`
	MemMax    float64 `json:"mem_max"`
	Snapshots int     `json:"snapshots"`
	Count     int     `json:"count"`
}

type PeakMinutesResp struct {
	Day     string       `json:"day"`
	Minutes []MinuteStat `json:"minutes"`
	Peaks   struct {
		CPU []MinuteStat `json:"cpu"`
		Mem []MinuteStat `json:"mem"`
	} `json:"peaks"`
	Count         int `json:"count"`
	SnapshotTotal int `json:"snapshot_total"`
}

type SnapshotSummary struct {
	ID           int     `json:"id"`
	Ts           float64 `json:"ts"`
	Trigger      string  `json:"trigger"`
	CPUPct       float64 `json:"cpu_pct"`
	MemPct       float64 `json:"mem_pct"`
	DiskReadBps  float64 `json:"disk_read_bps"`
	DiskWriteBps float64 `json:"disk_write_bps"`
	NetRecvBps   float64 `json:"net_recv_bps"`
	NetSentBps   float64 `json:"net_sent_bps"`
	ProcCount    int     `json:"proc_count"`
	TopProc      string  `json:"top_proc"`
}

type SnapshotDetail struct {
	SnapshotSummary
	System    SystemStats   `json:"system"`
	Processes []ProcessInfo `json:"processes"`
}

// ---- 应用时长 ----

type AppRangeRow struct {
	AppKey  string  `json:"app_key"`
	AppName string  `json:"app_name"`
	Seconds float64 `json:"seconds"`
	Days    int     `json:"days"`
	LastTs  float64 `json:"last_ts"`
}

type DaySeconds struct {
	Day     string  `json:"day"`
	Seconds float64 `json:"seconds"`
}

type AppsRangeResp struct {
	Start        string        `json:"start"`
	End          string        `json:"end"`
	TotalSeconds float64       `json:"total_seconds"`
	Apps         []AppRangeRow `json:"apps"`
	Days         []DaySeconds  `json:"days"`
	Current      CurrentApp    `json:"current"`
}

type HourTopApp struct {
	AppKey  string  `json:"app_key"`
	AppName string  `json:"app_name"`
	Seconds float64 `json:"seconds"`
}

type HourStat struct {
	Hour    int          `json:"hour"`
	Seconds float64      `json:"seconds"`
	Top     []HourTopApp `json:"top"`
}

type AppsHourlyResp struct {
	Day          string     `json:"day"`
	Hours        []HourStat `json:"hours"`
	TotalSeconds float64    `json:"total_seconds"`
}

type AppsCalendarResp struct {
	Start string       `json:"start"`
	End   string       `json:"end"`
	Days  []DaySeconds `json:"days"`
}

// ---- 系统诊断 ----

type DiagAppErrorEvent struct {
	Ts       float64 `json:"ts"`
	EventID  int     `json:"event_id"`
	Provider string  `json:"provider"`
	Message  string  `json:"message"`
}

type DiagAppError struct {
	App       string              `json:"app"`
	Count     int                 `json:"count"`
	LastTs    float64             `json:"last_ts"`
	Providers []string            `json:"providers"`
	Events    []DiagAppErrorEvent `json:"events"`
}

type DiagTimelineEvent struct {
	Ts       float64 `json:"ts"`
	Source   string  `json:"source"`
	Level    string  `json:"level"`
	Kind     string  `json:"kind"`
	Title    string  `json:"title"`
	Detail   string  `json:"detail"`
	Message  string  `json:"message"`
	EventID  int     `json:"event_id"`
	Provider string  `json:"provider"`
}

type DiagBoot struct {
	BootTime  float64 `json:"boot_time"`
	UptimeSec float64 `json:"uptime_sec"`
}

type DiagnosticsResp struct {
	Available   bool                `json:"available"`
	GeneratedAt float64             `json:"generated_at"`
	Days        int                 `json:"days"`
	AppErrors   []DiagAppError      `json:"app_errors"`
	Timeline    []DiagTimelineEvent `json:"timeline"`
	Boot        DiagBoot            `json:"boot"`
	Error       string              `json:"error"`
}

// ---- 格式化 ----

func fmtBytes(v float64) string {
	if v < 0 || math.IsNaN(v) {
		v = 0
	}
	const kb = 1024.0
	const mb = kb * 1024
	const gb = mb * 1024
	const tb = gb * 1024
	switch {
	case v >= tb:
		return fmt.Sprintf("%.1f TB", v/tb)
	case v >= gb:
		return fmt.Sprintf("%.1f GB", v/gb)
	case v >= mb:
		return fmt.Sprintf("%.0f MB", v/mb)
	case v >= kb:
		return fmt.Sprintf("%.0f KB", v/kb)
	default:
		return fmt.Sprintf("%.0f B", v)
	}
}

func fmtBps(v float64) string {
	return fmtBytes(v) + "/s"
}

func fmtDur(sec float64) string {
	if sec < 0 || math.IsNaN(sec) {
		sec = 0
	}
	s := int64(sec)
	switch {
	case s >= 86400:
		return fmt.Sprintf("%d天%d小时", s/86400, (s%86400)/3600)
	case s >= 3600:
		return fmt.Sprintf("%d小时%02d分", s/3600, (s%3600)/60)
	case s >= 60:
		return fmt.Sprintf("%d分%02d秒", s/60, s%60)
	default:
		return fmt.Sprintf("%d秒", s)
	}
}

func fmtDurShort(sec float64) string {
	if sec < 0 || math.IsNaN(sec) {
		sec = 0
	}
	s := int64(sec)
	switch {
	case s >= 3600:
		return fmt.Sprintf("%dh%02dm", s/3600, (s%3600)/60)
	case s >= 60:
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

func fmtClock(ts float64) string {
	if ts <= 0 {
		return "--:--:--"
	}
	return time.Unix(int64(ts), 0).Format("15:04:05")
}

func fmtHM(ts float64) string {
	if ts <= 0 {
		return "--:--"
	}
	return time.Unix(int64(ts), 0).Format("15:04")
}

func fmtDayClock(ts float64) string {
	if ts <= 0 {
		return "--"
	}
	return time.Unix(int64(ts), 0).Format("01-02 15:04")
}

func fmtDateTime(ts float64) string {
	if ts <= 0 {
		return "--"
	}
	return time.Unix(int64(ts), 0).Format("2006-01-02 15:04:05")
}

func fmtDate(ts float64) string {
	if ts <= 0 {
		return "--"
	}
	return time.Unix(int64(ts), 0).Format("2006-01-02")
}

func fmtCount(v float64) string {
	if math.IsNaN(v) {
		return "0"
	}
	if v >= 100000000 {
		return fmt.Sprintf("%.1f亿", v/100000000)
	}
	if v >= 10000 {
		return fmt.Sprintf("%.1f万", v/10000)
	}
	return fmt.Sprintf("%.0f", v)
}

func fmtPct(v float64) string {
	return fmt.Sprintf("%.1f%%", v)
}

func actionLabel(a string) string {
	switch a {
	case "light_recycle":
		return "轻量回收"
	case "deep_clean":
		return "深度清理"
	case "standby_purge":
		return "修剪 Standby"
	default:
		if a == "" {
			return "未执行"
		}
		return a
	}
}

func snapshotTriggerLabel(t string) string {
	switch t {
	case "high":
		return "高负载"
	case "periodic":
		return "周期"
	case "manual":
		return "手动"
	default:
		if t == "" {
			return "快照"
		}
		return t
	}
}

func policyStateLabel(s string) string {
	switch s {
	case "idle":
		return "等待采样"
	case "off":
		return "已关闭"
	case "cooldown":
		return "冷却中"
	case "watch":
		return "观察中"
	case "acted":
		return "已执行动作"
	case "good", "healthy":
		return "状态良好"
	case "remote":
		return "只读监控"
	default:
		if s == "" {
			return "未知"
		}
		return s
	}
}

func levelLabel(level string) string {
	switch level {
	case "good":
		return "良好"
	case "idle":
		return "等待数据"
	case "watch":
		return "观察"
	case "warn":
		return "预警"
	case "danger":
		return "危险"
	default:
		return level
	}
}

func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}

func todayStr() string {
	return time.Now().Format("2006-01-02")
}

func shiftDay(day string, delta int) string {
	t, err := time.ParseInLocation("2006-01-02", day, time.Local)
	if err != nil {
		return todayStr()
	}
	return t.AddDate(0, 0, delta).Format("2006-01-02")
}

func dayStartTs(day string) float64 {
	t, err := time.ParseInLocation("2006-01-02", day, time.Local)
	if err != nil {
		return 0
	}
	return float64(t.Unix())
}

func dayLabel(day string) string {
	t, err := time.ParseInLocation("2006-01-02", day, time.Local)
	if err != nil {
		return day
	}
	return t.Format("01月02日")
}

func weekdayLabel(day string) string {
	t, err := time.ParseInLocation("2006-01-02", day, time.Local)
	if err != nil {
		return ""
	}
	return []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}[t.Weekday()]
}
