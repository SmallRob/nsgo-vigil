package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/fleet"
)

func dayStartTs(day string) float64 {
	t, err := time.ParseInLocation("2006-01-02", day, time.Local)
	if err != nil {
		return 0
	}
	return float64(t.Unix())
}

// fakeBackend serves deterministic API responses for UI tests.
type fakeBackend struct {
	mu            sync.Mutex
	srv           *httptest.Server
	settings      fleet.Settings
	putCalls      []map[string]any
	resetCall     int
	actions       []string
	remoteToggles []string
	remoteCollect []string
}

func newFakeBackend(t *testing.T) *fakeBackend {
	t.Helper()
	now := float64(time.Now().Unix())
	st := fleet.Settings{
		HostID: "srv-demo-01", HostName: "demo-srv-01", IntervalSec: 2, ProcTopN: 10, AppPollSec: 1,
		DeepThresholdPct: 95, PredictThresholdPct: 88, EmergencyThresholdPct: 98,
		DeepCooldownMin: 15, LightCooldownMin: 5, EmergencyCooldownMin: 3,
		AutoGuard: true, PredictOnlyWhenBusy: true, BusyRuntimeMin: 5, StandbyPurgeEnabled: true,
		ProtectedProcesses: "sqlservr.exe,w3wp.exe", CleanupCPUGatePct: 85, CollectWatchdogSec: 45, PortsSnapshot: true,
		SampleRetentionDays: 7, ProcRetentionHours: 6, EventRetentionDays: 30,
		SnapshotEnabled: true, SnapshotIntervalSec: 300, SnapshotRetentionDays: 30,
		SnapshotHighCPUPct: 80, SnapshotHighMemPct: 85,
		RemoteMonitorEnabled: true, RemoteIntervalSec: 20, RemoteTimeoutSec: 20, RemoteEnvFile: `data/remote.env`,
		ServerHost: "0.0.0.0", ServerPort: 8752, AgentToken: "", AdminPasswordSet: true,
	}
	f := &fakeBackend{settings: st}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true, "ts": now, "host": st.HostID, "engine_alive": true})
	})
	mux.HandleFunc("/api/hosts", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"current": st.HostID, "hosts": []map[string]any{
			{"id": st.HostID, "name": "demo-srv-01", "platform": "Windows", "last_seen": now, "latest": map[string]any{"ts": now, "mem_pct": 82.4, "cpu_pct": 34.6}},
			{"id": "srv-remote-02", "name": "demo-srv-02", "platform": "Linux", "last_seen": now - 15, "latest": map[string]any{"ts": now - 15, "mem_pct": 41.2, "cpu_pct": 12.0}},
		}})
	})
	remoteHosts := func() map[string]any {
		return map[string]any{
			"available": true, "enabled": true, "interval_sec": 20, "timeout_sec": 20,
			"env_file": "data/remote.env", "count": 2, "online": 1,
			"hosts": []map[string]any{
				{"id": "ssh-node1", "short_id": "node1", "name": "demo-node-01", "host": "192.0.2.11", "port": 22,
					"user": "root", "group": "prod", "note": "Demo Node 01", "enabled": true, "online": true,
					"last_seen": now - 5, "latency_ms": 320, "last_error": "", "platform": "Linux · Ubuntu 22.04.5 LTS",
					"latest": map[string]any{"ts": now - 5, "mem_pct": 62.3, "cpu_pct": 3.6}},
				{"id": "ssh-node2", "short_id": "node2", "name": "demo-node-02", "host": "192.0.2.12", "port": 22,
					"user": "root", "group": "edge", "note": "Edge ARM", "enabled": true, "online": false,
					"last_seen": now - 300, "latency_ms": nil, "last_error": "timed out", "platform": "Linux · Debian 12",
					"latest": nil},
			},
		}
	}
	mux.HandleFunc("/api/remote-hosts", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, remoteHosts())
	})
	mux.HandleFunc("/api/remote-hosts/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/api/remote-hosts/")
		if strings.HasSuffix(rest, "/collect") {
			sid := strings.TrimSuffix(rest, "/collect")
			f.mu.Lock()
			f.remoteCollect = append(f.remoteCollect, sid)
			f.mu.Unlock()
			writeJSON(w, map[string]any{"ok": true, "latency_ms": 123, "host_id": "ssh-" + sid})
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.remoteToggles = append(f.remoteToggles, rest)
		f.mu.Unlock()
		st := remoteHosts()
		for _, h := range st["hosts"].([]map[string]any) {
			if h["short_id"] == rest {
				if v, ok := body["enabled"].(bool); ok {
					h["enabled"] = v
				}
			}
		}
		writeJSON(w, map[string]any{"ok": true, "status": st, "host": st["hosts"].([]map[string]any)[0]})
	})
	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, map[string]any{"settings": f.settings})
		case http.MethodPut:
			var patch map[string]any
			_ = json.NewDecoder(r.Body).Decode(&patch)
			f.mu.Lock()
			f.putCalls = append(f.putCalls, patch)
			if v, ok := patch["auto_guard"].(bool); ok {
				f.settings.AutoGuard = v
			}
			if v, ok := patch["deep_threshold_pct"].(float64); ok {
				f.settings.DeepThresholdPct = v
			}
			if v, ok := patch["predict_threshold_pct"].(float64); ok {
				f.settings.PredictThresholdPct = v
			}
			if v, ok := patch["emergency_threshold_pct"].(float64); ok {
				f.settings.EmergencyThresholdPct = v
			}
			if v, ok := patch["host_name"].(string); ok {
				f.settings.HostName = v
			}
			if v, ok := patch["remote_monitor_enabled"].(bool); ok {
				f.settings.RemoteMonitorEnabled = v
			}
			if v, ok := patch["remote_interval_sec"].(float64); ok {
				f.settings.RemoteIntervalSec = int(v)
			}
			resp := f.settings
			f.mu.Unlock()
			writeJSON(w, map[string]any{"ok": true, "settings": resp})
		}
	})
	mux.HandleFunc("/api/settings/reset", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.resetCall++
		f.mu.Unlock()
		writeJSON(w, map[string]any{"ok": true, "settings": f.settings})
	})
	mux.HandleFunc("/api/actions/", func(w http.ResponseWriter, r *http.Request) {
		action := strings.TrimPrefix(r.URL.Path, "/api/actions/")
		f.mu.Lock()
		f.actions = append(f.actions, action)
		f.mu.Unlock()
		writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"action": action, "count": 8, "reclaimed_hint": 734003200.0, "ts": now}})
	})
	mux.HandleFunc("/api/overview", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, overviewFixture(now))
	})
	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"events": []map[string]any{
			{"ts": now - 60, "level": "success", "kind": "action", "title": "已执行 light_recycle", "detail": "预测预警：内存 88.4% ≥ 88%", "value": 8},
			{"ts": now - 1800, "level": "info", "kind": "action", "title": "手动执行 light_recycle", "detail": "手动触发", "value": 6},
			{"ts": now - 5400, "level": "warn", "kind": "policy", "title": "采集线程卡死已自愈", "detail": "无进展 47 秒，已重启采集线程", "value": 0},
			{"ts": now - 7200, "level": "info", "kind": "system", "title": "界面已解锁", "detail": "管理员解锁成功", "value": 0},
		}})
	})
	mux.HandleFunc("/api/ports", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ports": []map[string]any{
			{"proto": "tcp", "ip": "0.0.0.0", "port": 8752, "pid": 8124, "name": "pythonw.exe"},
			{"proto": "tcp", "ip": "0.0.0.0", "port": 1433, "pid": 1752, "name": "sqlservr.exe"},
			{"proto": "tcp", "ip": "0.0.0.0", "port": 3389, "pid": 1120, "name": "svchost.exe"},
			{"proto": "tcp", "ip": "127.0.0.1", "port": 4873, "pid": 4312, "name": "node.exe"},
		}, "count": 4})
	})
	mux.HandleFunc("/api/series", func(w http.ResponseWriter, r *http.Request) {
		metric := r.URL.Query().Get("metric")
		window := r.URL.Query().Get("window")
		label := map[string]string{"mem_pct": "内存占用 %", "cpu_pct": "CPU 占用 %", "disk_pct": "磁盘占用 %", "net_recv_bps": "下行速率 B/s", "net_sent_bps": "上行速率 B/s"}[metric]
		if label == "" {
			label = metric
		}
		var pts [][]float64
		n := 120
		span := map[string]float64{"1h": 3600, "6h": 21600, "24h": 86400, "7d": 604800}[window]
		if span == 0 {
			span = 3600
		}
		for i := 0; i < n; i++ {
			ts := now - span + span*float64(i)/float64(n-1)
			v := seriesValue(metric, i, n)
			pts = append(pts, []float64{ts, v})
		}
		writeJSON(w, map[string]any{"metric": metric, "label": label, "window": window, "points": pts, "count": len(pts)})
	})
	mux.HandleFunc("/api/realtime", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, realtimeFixture(now))
	})
	mux.HandleFunc("/api/peak-minutes", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, peaksFixture(r.URL.Query().Get("day"), now))
	})
	mux.HandleFunc("/api/snapshots/near", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ts": now, "window": 480, "snapshots": snapshotListFixture(now)[:3], "count": 3})
	})
	mux.HandleFunc("/api/snapshots/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, snapshotDetailFixture(now))
	})
	mux.HandleFunc("/api/snapshots", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"snapshots": snapshotListFixture(now), "count": 6})
	})
	mux.HandleFunc("/api/apps/range", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, appsRangeFixture(now))
	})
	mux.HandleFunc("/api/apps/hourly", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, appsHourlyFixture(now))
	})
	mux.HandleFunc("/api/apps/calendar", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, appsCalendarFixture(now))
	})
	mux.HandleFunc("/api/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, diagnosticsFixture(now))
	})
	mux.HandleFunc("/api/stream", func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		ov := overviewFixture(now)
		procs, _ := ov["processes"].([]map[string]any)
		pol, _ := ov["policy"].(map[string]any)
		payload := map[string]any{
			"ts": now, "system": ov["system"], "processes": procs[:8],
			"policy": pol["state"], "last_action": ov["last_action"],
		}
		b, _ := json.Marshal(payload)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func seriesValue(metric string, i, n int) float64 {
	switch metric {
	case "mem_pct":
		return 80 + 4*sin(float64(i)/float64(n)*6.28) + 0.6*sin(float64(i)*0.9)
	case "cpu_pct":
		return 34 + 16*sin(float64(i)/float64(n)*9.4) + 5*cosf(float64(i)*0.7)
	case "disk_pct":
		return 88.7 + 0.2*sin(float64(i)/float64(n)*3.14)
	case "net_recv_bps":
		return 42000 + 28000*sin(float64(i)/float64(n)*12.5)
	case "net_sent_bps":
		return 12000 + 9000*cosf(float64(i)/float64(n)*10)
	}
	return 10
}

func sin(x float64) float64 { return float64(int64(1000*sinf(x))) / 1000 }

func sinf(x float64) float64 {
	// small local sine to avoid importing math in fixtures
	const twopi = 6.283185307179586
	x = x - twopi*float64(int(x/twopi))
	term, sum := x, x
	for n := 1; n < 9; n++ {
		term *= -x * x / float64((2*n)*(2*n+1))
		sum += term
	}
	return sum
}

func cosf(x float64) float64 { return sinf(x + 1.5707963267948966) }

func overviewFixture(now float64) map[string]any {
	procs := []map[string]any{
		{"pid": 1752, "name": "sqlservr.exe", "cpu_pct": 2.6, "mem_rss": 33.2 * 1024 * 1024 * 1024, "threads": 114, "handles": 2140, "username": `NT SERVICE\MSSQLSERVER`, "io_read_bps": 1200000, "io_write_bps": 420000},
		{"pid": 23732, "name": "w3wp.exe", "cpu_pct": 7.7, "mem_rss": 2.6 * 1024 * 1024 * 1024, "threads": 120, "handles": 980, "username": `IIS APPPOOL\DefaultAppPool`, "io_read_bps": 80000, "io_write_bps": 60000},
		{"pid": 29156, "name": "MsMpEng.exe", "cpu_pct": 15.3, "mem_rss": 640 * 1024 * 1024, "threads": 48, "handles": 1420, "username": `NT AUTHORITY\SYSTEM`},
		{"pid": 9564, "name": "CodeEditor.exe", "cpu_pct": 12.5, "mem_rss": 350 * 1024 * 1024, "threads": 19, "handles": 320, "username": `Administrator`},
		{"pid": 68012, "name": "Doubao.exe", "cpu_pct": 1.4, "mem_rss": 152 * 1024 * 1024, "threads": 25, "handles": 410, "username": `Administrator`},
		{"pid": 832, "name": "lsass.exe", "cpu_pct": 9.1, "mem_rss": 251 * 1024 * 1024, "threads": 52, "handles": 1800, "username": `NT AUTHORITY\SYSTEM`},
		{"pid": 10532, "name": "TfsJobAgent.exe", "cpu_pct": 0.3, "mem_rss": 1.3 * 1024 * 1024 * 1024, "threads": 58, "handles": 720, "username": `NT AUTHORITY\SYSTEM`},
		{"pid": 4352, "name": "WmiPrvSE.exe", "cpu_pct": 6.5, "mem_rss": 87 * 1024 * 1024, "threads": 11, "handles": 210, "username": `NT AUTHORITY\SYSTEM`},
	}
	return map[string]any{
		"ts": now,
		"host": map[string]any{"id": "srv-demo-01", "name": "demo-srv-01", "info": map[string]any{
			"hostname": "demo-srv-01", "platform": "Windows-2022Server-10.0.20348-SP0", "cpu_cores": 8,
			"total_memory": 68719476736.0, "boot_time": now - 45*86400,
		}},
		"system": map[string]any{
			"ts": now, "cpu_pct": 34.6, "mem_pct": 82.4, "mem_used": 56.7 * 1024 * 1024 * 1024, "mem_total": 68719476736.0,
			"swap_pct": 11.9, "disk_pct": 88.7, "disk_free": 61.2 * 1024 * 1024 * 1024,
			"disk_read_bps": 512000, "disk_write_bps": 220000, "net_recv_bps": 42000, "net_sent_bps": 125000,
			"load1": 1.68, "procs_total": 349, "procs_running": 3, "commit_pct": 54, "commit_total": 84 * 1024 * 1024 * 1024,
			"cache_bytes": 9.3 * 1024 * 1024 * 1024, "handle_count": 208000, "net_conns": 112, "uptime_sec": 45*86400 + 17*3600,
			"cpu_cores": []float64{28, 41, 55, 36, 22, 48, 33, 17}, "temp_cpu": 52.0, "cpu_freq": 3000,
		},
		"gauge":     map[string]any{"mem_pct": 82.4, "level": "good", "advice": "内存状态良好，无需清理", "mem_used": 56.7 * 1024 * 1024 * 1024, "mem_total": 68719476736.0, "mem_available": 11.2 * 1024 * 1024 * 1024},
		"processes": procs,
		"apps": map[string]any{
			"current": map[string]any{"app": "Code Editor", "key": "code-editor", "since": now - 1840, "title": "Vigil 客户端重构 · Code Editor"},
			"today": []map[string]any{
				{"app_key": "code-editor", "app_name": "Code Editor", "seconds": 14220},
				{"app_key": "chrome", "app_name": "Google Chrome", "seconds": 9860},
				{"app_key": "code", "app_name": "Visual Studio Code", "seconds": 7210},
				{"app_key": "wechat", "app_name": "微信", "seconds": 3120},
				{"app_key": "ssms", "app_name": "SQL Server Management Studio", "seconds": 1540},
			},
			"recent_runtime_sec": 420,
		},
		"policy": map[string]any{
			"settings": map[string]any{
				"deep_threshold_pct": 95, "predict_threshold_pct": 88, "emergency_threshold_pct": 98,
				"deep_cooldown_min": 15, "light_cooldown_min": 5, "emergency_cooldown_min": 3,
				"auto_guard": true, "predict_only_when_busy": true, "busy_runtime_min": 5,
				"standby_purge_enabled": true, "interval_sec": 2,
			},
			"state": map[string]any{"state": "healthy", "reason": "内存 82.4%，处于安全区间", "next_in_sec": nil},
		},
		"last_action":       map[string]any{"action": "light_recycle", "level": "info", "message": "", "reclaimed": 734003200.0, "count": 8, "ts": now - 600},
		"last_manual_clean": map[string]any{"ts": now - 2200, "action": "light_recycle", "reclaimed": 524288000.0, "count": 6},
	}
}

func realtimeFixture(now float64) map[string]any {
	pts := make([]map[string]any, 0, 30)
	for i := 0; i < 30; i++ {
		ts := now - float64(29-i)*2
		cores := make([]float64, 8)
		for c := range cores {
			cores[c] = 20 + 30*sinf(float64(i)*0.3+float64(c)*0.9) + 10
		}
		pts = append(pts, map[string]any{
			"ts": ts, "cpu_pct": 32 + 14*sinf(float64(i)*0.35), "mem_pct": 82 + 0.8*sinf(float64(i)*0.2),
			"disk_read_bps": 400000 + 200000*sinf(float64(i)*0.4), "disk_write_bps": 200000 + 90000*cosf(float64(i)*0.3),
			"net_recv_bps": 40000 + 20000*sinf(float64(i)*0.5), "net_sent_bps": 120000 + 50000*cosf(float64(i)*0.4),
			"cpu_cores": cores, "temp_cpu": 52.0, "cpu_freq": 3000,
		})
	}
	ov := overviewFixture(now)
	return map[string]any{
		"ts": now, "seconds": 60, "points": pts,
		"system":    ov["system"],
		"processes": ov["processes"],
	}
}

func peaksFixture(day string, now float64) map[string]any {
	if day == "" {
		day = time.Now().Format("2006-01-02")
	}
	base := dayStartTs(day)
	mins := []map[string]any{}
	for m := 0; m < 24*60; m += 2 {
		ts := base + float64(m*60)
		if ts > now {
			break
		}
		cpu := 22 + 18*sinf(float64(m)*0.03) + 8*sinf(float64(m)*0.31)
		mem := 78 + 5*sinf(float64(m)*0.008) + 1.2*sinf(float64(m)*0.11)
		mins = append(mins, map[string]any{
			"ts": ts, "cpu_avg": cpu, "cpu_max": cpu + 9 + 4*sinf(float64(m)), "mem_avg": mem, "mem_max": mem + 2.4,
			"snapshots": map[bool]int{true: 1, false: 0}[m%30 == 0], "count": 30,
		})
	}
	// top peaks by max
	sortBy := func(key string) []map[string]any {
		out := make([]map[string]any, len(mins))
		copy(out, mins)
		for i := 0; i < len(out); i++ {
			for j := i + 1; j < len(out); j++ {
				if out[j][key].(float64) > out[i][key].(float64) {
					out[i], out[j] = out[j], out[i]
				}
			}
		}
		if len(out) > 8 {
			out = out[:8]
		}
		return out
	}
	return map[string]any{"day": day, "minutes": mins, "peaks": map[string]any{"cpu": sortBy("cpu_max"), "mem": sortBy("mem_max")}, "count": len(mins), "snapshot_total": len(mins) / 30}
}

func snapshotListFixture(now float64) []map[string]any {
	out := []map[string]any{}
	for i := 0; i < 6; i++ {
		out = append(out, map[string]any{
			"id": 120 + i, "ts": now - float64(i)*900, "trigger": []string{"periodic", "high", "manual"}[i%3],
			"cpu_pct": 35 + float64(i)*7, "mem_pct": 81 + float64(i)*1.5,
			"disk_read_bps": 420000, "disk_write_bps": 180000, "net_recv_bps": 45000, "net_sent_bps": 118000,
			"proc_count": 48, "top_proc": []string{"sqlservr.exe", "MsMpEng.exe", "w3wp.exe"}[i%3],
		})
	}
	return out
}

func snapshotDetailFixture(now float64) map[string]any {
	ov := overviewFixture(now)
	return map[string]any{
		"id": 123, "ts": now - 900, "trigger": "high",
		"cpu_pct": 78.2, "mem_pct": 90.4, "disk_read_bps": 520000, "disk_write_bps": 260000,
		"net_recv_bps": 48000, "net_sent_bps": 131000, "proc_count": 48, "top_proc": "sqlservr.exe",
		"system": ov["system"], "processes": ov["processes"],
	}
}

func appsRangeFixture(now float64) map[string]any {
	today := time.Now()
	apps := []map[string]any{
		{"app_key": "code-editor", "app_name": "Code Editor", "seconds": 14220, "days": 6, "last_ts": now},
		{"app_key": "chrome", "app_name": "Google Chrome", "seconds": 9860, "days": 5, "last_ts": now - 3600},
		{"app_key": "code", "app_name": "Visual Studio Code", "seconds": 7210, "days": 4, "last_ts": now - 7200},
		{"app_key": "wechat", "app_name": "微信", "seconds": 3120, "days": 6, "last_ts": now - 600},
		{"app_key": "ssms", "app_name": "SQL Server Management Studio", "seconds": 1540, "days": 2, "last_ts": now - 86400},
		{"app_key": "excel", "app_name": "Microsoft Excel", "seconds": 980, "days": 3, "last_ts": now - 2*86400},
	}
	days := []map[string]any{}
	for i := 13; i >= 0; i-- {
		d := today.AddDate(0, 0, -i).Format("2006-01-02")
		sec := 9000 + 6000*sinf(float64(i)*0.7) + 2500
		if i == 0 {
			sec = 10200
		}
		days = append(days, map[string]any{"day": d, "seconds": sec})
	}
	total := 0.0
	for _, a := range apps {
		total += a["seconds"].(float64)
	}
	return map[string]any{
		"start": today.AddDate(0, 0, -6).Format("2006-01-02"), "end": today.Format("2006-01-02"),
		"total_seconds": total, "apps": apps, "days": days,
		"current": map[string]any{"app": "Code Editor", "key": "code-editor", "since": now - 1840, "title": "Vigil 客户端重构"},
	}
}

func appsHourlyFixture(now float64) map[string]any {
	hours := []map[string]any{}
	names := []string{"Code Editor", "Google Chrome", "Visual Studio Code"}
	for h := 0; h < 24; h++ {
		sec := 0.0
		if h >= 8 && h <= 22 {
			sec = 900 + 1800*sinf(float64(h-8)*0.55) + 600
		}
		top := []map[string]any{}
		if sec > 0 {
			top = append(top, map[string]any{"app_key": "code-editor", "app_name": names[h%3], "seconds": sec * 0.6})
		}
		hours = append(hours, map[string]any{"hour": h, "seconds": sec, "top": top})
	}
	return map[string]any{"day": time.Now().Format("2006-01-02"), "hours": hours, "total_seconds": 18200.0}
}

func appsCalendarFixture(now float64) map[string]any {
	today := time.Now()
	days := []map[string]any{}
	for i := 370; i >= 0; i-- {
		d := today.AddDate(0, 0, -i).Format("2006-01-02")
		wd := today.AddDate(0, 0, -i).Weekday()
		sec := 0.0
		if wd != time.Saturday && wd != time.Sunday {
			sec = 5400 + 4200*sinf(float64(i)*0.23) + 1800
			if i%9 == 0 {
				sec = 0
			}
		} else if i%4 == 0 {
			sec = 2400
		}
		days = append(days, map[string]any{"day": d, "seconds": sec})
	}
	return map[string]any{"start": days[0]["day"], "end": days[len(days)-1]["day"], "days": days}
}

func diagnosticsFixture(now float64) map[string]any {
	return map[string]any{
		"available": true, "generated_at": now, "days": 7,
		"boot": map[string]any{"boot_time": now - 45*86400, "uptime_sec": 45*86400 + 17*3600},
		"app_errors": []map[string]any{
			{"app": "Doubao.exe", "count": 4, "last_ts": now - 7200, "providers": []string{"Application Error", "Windows Error Reporting"}, "events": []map[string]any{
				{"ts": now - 7200, "event_id": 1000, "provider": "Application Error", "message": "错误应用程序名称: Doubao.exe，版本: 1.24.3.0，错误模块名称: ntdll.dll，异常代码: 0xc0000005"},
				{"ts": now - 36000, "event_id": 1000, "provider": "Application Error", "message": "错误应用程序名称: Doubao.exe，版本: 1.24.3.0，错误模块名称: libcef.dll"},
				{"ts": now - 90000, "event_id": 1002, "provider": "Application Hang", "message": "程序 Doubao.exe 停止与 Windows 交互"},
			}},
			{"app": "CodeEditor.exe", "count": 2, "last_ts": now - 86400, "providers": []string{"Application Hang"}, "events": []map[string]any{
				{"ts": now - 86400, "event_id": 1002, "provider": "Application Hang", "message": "程序 CodeEditor.exe 停止响应"},
			}},
		},
		"timeline": []map[string]any{
			{"ts": now - 120, "source": "vigil", "level": "info", "kind": "action", "title": "已执行 light_recycle", "detail": "预测预警：内存 88.4% ≥ 88%", "message": ""},
			{"ts": now - 5400, "source": "vigil", "level": "warn", "kind": "vigil", "title": "采集线程卡死已自愈", "detail": "无进展 47 秒，已重启采集线程", "message": ""},
			{"ts": now - 7200, "source": "windows", "level": "错误", "kind": "system", "title": "应用程序崩溃", "detail": "Doubao.exe · Application Error", "message": "错误应用程序名称: Doubao.exe"},
			{"ts": now - 50000, "source": "windows", "level": "信息", "kind": "system", "title": "系统启动", "detail": "Windows 2022 Server 启动", "message": ""},
			{"ts": now - 86000, "source": "windows", "level": "信息", "kind": "system", "title": "系统睡眠/唤醒", "detail": "从睡眠状态恢复", "message": ""},
		},
		"error": "",
	}
}
