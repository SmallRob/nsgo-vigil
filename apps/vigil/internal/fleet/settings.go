package fleet

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-ui/pkg/dialog"
	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo-ui/pkg/primitive"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func ftoa(v float64) string {
	if v == math.Trunc(v) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func itoa(v int) string { return strconv.Itoa(v) }

func parseFloat(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func parseInt(s string) (int, bool) {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, false
	}
	return v, true
}

// validateDraft returns an error message for one form field, or "".
func (s *Store) validateDraft(key string) string {
	val := s.draftVal(key)
	checkFloat := func(min, max float64) string {
		v, ok := parseFloat(val)
		if !ok {
			return "请输入数字"
		}
		if v < min || v > max {
			return fmt.Sprintf("范围 %.0f–%.0f", min, max)
		}
		return ""
	}
	checkInt := func(min, max int) string {
		v, ok := parseInt(val)
		if !ok {
			return "请输入整数"
		}
		if v < min || v > max {
			return fmt.Sprintf("范围 %d–%d", min, max)
		}
		return ""
	}
	switch key {
	case "deep_threshold_pct", "predict_threshold_pct", "emergency_threshold_pct":
		if msg := checkFloat(1, 100); msg != "" {
			return msg
		}
		// cross-field ordering
		p, ok1 := parseFloat(s.draft["predict_threshold_pct"].Get())
		d, ok2 := parseFloat(s.draft["deep_threshold_pct"].Get())
		e, ok3 := parseFloat(s.draft["emergency_threshold_pct"].Get())
		if ok1 && ok2 && ok3 {
			if !(p < d && d < e) {
				if key == "predict_threshold_pct" && p >= d {
					return "需小于深度阈值"
				}
				if key == "deep_threshold_pct" && (d <= p || d >= e) {
					return "需介于预测与紧急阈值之间"
				}
				if key == "emergency_threshold_pct" && e <= d {
					return "需大于深度阈值"
				}
			}
		}
		return ""
	case "cleanup_cpu_gate_pct", "snapshot_high_cpu_pct", "snapshot_high_mem_pct":
		return checkFloat(1, 100)
	case "busy_runtime_min":
		return checkInt(1, 240)
	case "deep_cooldown_min", "light_cooldown_min", "emergency_cooldown_min":
		return checkInt(1, 240)
	case "interval_sec":
		return checkFloat(0.5, 60)
	case "proc_top_n":
		return checkInt(1, 100)
	case "app_poll_sec":
		return checkFloat(0.2, 30)
	case "collect_watchdog_sec":
		return checkInt(10, 600)
	case "sample_retention_days":
		return checkInt(1, 90)
	case "proc_retention_hours":
		return checkInt(1, 168)
	case "event_retention_days":
		return checkInt(1, 365)
	case "snapshot_retention_days":
		return checkInt(1, 365)
	case "snapshot_interval_sec":
		return checkInt(30, 3600)
	case "server_port":
		return checkInt(1, 65535)
	case "server_host":
		if strings.TrimSpace(val) == "" {
			return "不能为空"
		}
		return ""
	case "admin_password":
		if val != "" && len([]rune(val)) < 4 {
			return "至少 4 位"
		}
		return ""
	case "host_id", "host_name":
		if strings.TrimSpace(val) == "" {
			return "不能为空"
		}
		return ""
	case "remote_interval_sec":
		return checkInt(5, 600)
	}
	return ""
}

// buildSettingsPatch validates every field and returns the PUT body.
func (s *Store) buildSettingsPatch() (map[string]any, string) {
	firstErr := ""
	for _, k := range draftKeys {
		if msg := s.validateDraft(k); msg != "" {
			firstErr = settingsFieldLabel(k) + "：" + msg
			break
		}
	}
	if firstErr != "" {
		return nil, firstErr
	}
	f := func(k string) float64 { v, _ := parseFloat(s.draft[k].Get()); return v }
	i := func(k string) int { v, _ := parseInt(s.draft[k].Get()); return v }
	b := func(k string) bool { return s.draftBool[k].Get() }
	patch := map[string]any{
		"deep_threshold_pct":      f("deep_threshold_pct"),
		"predict_threshold_pct":   f("predict_threshold_pct"),
		"emergency_threshold_pct": f("emergency_threshold_pct"),
		"cleanup_cpu_gate_pct":    f("cleanup_cpu_gate_pct"),
		"busy_runtime_min":        i("busy_runtime_min"),
		"deep_cooldown_min":       i("deep_cooldown_min"),
		"light_cooldown_min":      i("light_cooldown_min"),
		"emergency_cooldown_min":  i("emergency_cooldown_min"),
		"interval_sec":            f("interval_sec"),
		"proc_top_n":              i("proc_top_n"),
		"app_poll_sec":            f("app_poll_sec"),
		"collect_watchdog_sec":    i("collect_watchdog_sec"),
		"sample_retention_days":   i("sample_retention_days"),
		"proc_retention_hours":    i("proc_retention_hours"),
		"event_retention_days":    i("event_retention_days"),
		"snapshot_retention_days": i("snapshot_retention_days"),
		"snapshot_interval_sec":   i("snapshot_interval_sec"),
		"snapshot_high_cpu_pct":   f("snapshot_high_cpu_pct"),
		"snapshot_high_mem_pct":   f("snapshot_high_mem_pct"),
		"server_host":             strings.TrimSpace(s.draft["server_host"].Get()),
		"server_port":             i("server_port"),
		"agent_token":             s.draft["agent_token"].Get(),
		"protected_processes":     s.draft["protected_processes"].Get(),
		"host_id":                 strings.TrimSpace(s.draft["host_id"].Get()),
		"host_name":               strings.TrimSpace(s.draft["host_name"].Get()),
		"auto_guard":              b("auto_guard"),
		"predict_only_when_busy":  b("predict_only_when_busy"),
		"standby_purge_enabled":   b("standby_purge_enabled"),
		"ports_snapshot":          b("ports_snapshot"),
		"snapshot_enabled":        b("snapshot_enabled"),
		"remote_monitor_enabled":  b("remote_monitor_enabled"),
		"remote_interval_sec":     i("remote_interval_sec"),
		"remote_env_file":         strings.TrimSpace(s.draft["remote_env_file"].Get()),
	}
	if pwd := strings.TrimSpace(s.draft["admin_password"].Get()); pwd != "" {
		patch["admin_password"] = pwd
	}
	return patch, ""
}

func settingsFieldLabel(key string) string {
	labels := map[string]string{
		"deep_threshold_pct": "深度清理阈值", "predict_threshold_pct": "预测预警阈值", "emergency_threshold_pct": "紧急保护阈值",
		"cleanup_cpu_gate_pct": "CPU 门控", "busy_runtime_min": "繁忙判定时长", "deep_cooldown_min": "深度清理冷却",
		"light_cooldown_min": "轻量回收冷却", "emergency_cooldown_min": "紧急保护冷却", "interval_sec": "采样周期",
		"proc_top_n": "进程记录 Top N", "app_poll_sec": "前台应用轮询周期", "collect_watchdog_sec": "采集看门狗",
		"sample_retention_days": "采样保留天数", "proc_retention_hours": "进程样本保留小时", "event_retention_days": "事件保留天数",
		"snapshot_retention_days": "快照保留天数", "snapshot_interval_sec": "常规快照间隔", "snapshot_high_cpu_pct": "高负载快照 CPU 阈值",
		"snapshot_high_mem_pct": "高负载快照内存阈值", "server_host": "监听地址", "server_port": "监听端口",
		"admin_password": "管理员密码", "host_id": "主机 ID", "host_name": "主机名称",
		"remote_interval_sec": "远程采集周期", "remote_monitor_enabled": "远程主机监控", "remote_env_file": "remote.env 路径",
	}
	if l, ok := labels[key]; ok {
		return l
	}
	return key
}

// ---- settings dialog ----

func (s *Store) settingsDialog(cx *core.Scope) core.Node {
	tabsDef := []tabItem{
		{"policy", "阈值与门控"},
		{"sample", "冷却与采样"},
		{"storage", "存储与服务"},
		{"remote", "远程主机"},
		{"advanced", "高级"},
	}
	panels := []core.Node{
		tabPanel("policy", s.settingsScroll(
			s.fieldRow("预测预警阈值", "内存达到该值后进入轻量回收观察（%）", "predict_threshold_pct", "%"),
			s.fieldRow("深度清理阈值", "内存达到该值后执行深度清理（%）", "deep_threshold_pct", "%"),
			s.fieldRow("紧急保护阈值", "达到后忽略冷却立即深度清理（%）", "emergency_threshold_pct", "%"),
			s.fieldRow("CPU 门控阈值", "CPU 高于该值时推迟清理，紧急保护除外（%）", "cleanup_cpu_gate_pct", "%"),
			divider(),
			s.switchRow("自动守护", "总开关：关闭后仅手动清理，策略线程不动作", "auto_guard"),
			s.switchRow("仅在繁忙时预测回收", "近期有前台应用运行时长时才触发轻量回收", "predict_only_when_busy"),
			s.fieldRow("繁忙判定时长", "近 5 分钟内前台应用活跃时长达到该值视为繁忙（分钟）", "busy_runtime_min", "分"),
			s.switchRow("深度清理顺带修剪 Standby", "压缩工作集后同时清空待机页缓存", "standby_purge_enabled"),
			s.fieldRow("追加保护进程", "逗号分隔的进程名，例如 sqlservr.exe,w3wp.exe", "protected_processes", ""),
		)),
		tabPanel("sample", s.settingsScroll(
			s.fieldRow("深度清理冷却", "两次深度清理之间的最短间隔（分钟）", "deep_cooldown_min", "分"),
			s.fieldRow("轻量回收冷却", "两次轻量回收之间的最短间隔（分钟）", "light_cooldown_min", "分"),
			s.fieldRow("紧急保护冷却", "两次紧急清理之间的最短间隔（分钟）", "emergency_cooldown_min", "分"),
			divider(),
			s.fieldRow("系统采样周期", "系统指标采样与落库间隔（秒）", "interval_sec", "秒"),
			s.fieldRow("进程记录 Top N", "每轮写入数据库的进程数量", "proc_top_n", "个"),
			s.fieldRow("前台应用轮询周期", "采集当前前台应用的间隔（秒）", "app_poll_sec", "秒"),
			s.fieldRow("采集看门狗", "采集线程无进展超过该秒数即判定卡死并自愈", "collect_watchdog_sec", "秒"),
			s.switchRow("监听端口快照", "周期性采集监听端口（协议 / 地址 / PID）", "ports_snapshot"),
		)),
		tabPanel("storage", s.settingsScroll(
			s.fieldRow("采样保留天数", "系统采样（2 秒一条）保留时长（天）", "sample_retention_days", "天"),
			s.fieldRow("进程样本保留", "进程明细采样保留时长（小时）", "proc_retention_hours", "小时"),
			s.fieldRow("事件保留天数", "动作 / 策略 / 自愈事件保留时长（天）", "event_retention_days", "天"),
			s.fieldRow("快照保留天数", "性能回溯快照保留时长（天）", "snapshot_retention_days", "天"),
			divider(),
			s.switchRow("记录回溯快照", "周期与高负载时留存快照，供趋势回溯查看", "snapshot_enabled"),
			s.fieldRow("常规快照间隔", "周期性快照的间隔（秒）", "snapshot_interval_sec", "秒"),
			s.fieldRow("高负载快照 CPU 阈值", "CPU 达到该值额外留存快照（%）", "snapshot_high_cpu_pct", "%"),
			s.fieldRow("高负载快照内存阈值", "内存达到该值额外留存快照（%）", "snapshot_high_mem_pct", "%"),
			divider(),
			s.fieldRow("监听地址", "后端监听地址，0.0.0.0 允许内网访问", "server_host", ""),
			s.fieldRow("监听端口", "后端 HTTP 端口（修改后需重启守护进程）", "server_port", ""),
			s.fieldRow("Agent 上报口令", "远程 agent 上报时的 X-Vigil-Token", "agent_token", ""),
			s.fieldRow("管理员密码", "网页版锁定后的解锁密码；留空表示不修改", "admin_password", ""),
		)),
		tabPanel("remote", s.settingsScroll(
			s.switchRow("启用远程 Linux 主机监控", "通过 SSH 采集 Linux 服务器（读取 remote.env 中的主机与凭据，只读）", "remote_monitor_enabled"),
			s.fieldRow("远程采集周期", "每台 Linux 主机的 SSH 采集间隔（秒，5–600）", "remote_interval_sec", "秒"),
			s.fieldRow("remote.env 路径", "远程主机清单与凭据文件，留空使用 $VIGIL_HOME/data/remote.env", "remote_env_file", ""),
			divider(),
			core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
				core.Text{Content: "已配置主机", Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
				core.Text{ContentFunc: func() string {
					st := s.remoteHosts.Get()
					if !st.Available {
						return "远程采集不可用（请检查 paramiko 与 remote.env）"
					}
					return fmt.Sprintf("%d 台 · 在线 %d 台 · 每 %d 秒采集 · %s", st.Count, st.Online, st.IntervalSec, st.EnvFile)
				}, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted, FlexGrow: 1, MinWidth: core.Pt(0)}, MaxLines: 1},
				nsgoui.Button{Text: "刷新", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TestID: "remote-refresh",
					OnPress: func() { s.loadRemoteHosts() }},
			),
			core.Dynamic(func(cx *core.Scope) core.Node {
				return core.VStack(core.Style{Gap: 8}, s.remoteHostNodes(cx)...)
			}),
			core.Text{Content: "主机启停与「采集」即时生效，不随本弹窗的保存按钮提交；新增或停用主机请在 remote.env 文件维护，Vigil 会自动同步。", Style: core.Style{FontSize: 11, LineHeight: 16, Color: core.ColorTextMuted}},
		)),
		tabPanel("advanced", s.settingsScroll(
			s.fieldRow("主机 ID", "多机汇总时的唯一标识（留空自动生成）", "host_id", ""),
			s.fieldRow("主机名称", "界面与远程列表显示的名称", "host_name", ""),
			divider(),
			core.VStack(core.Style{Gap: 6, Padding: core.All(12), CornerRadius: 12, Background: ui.ColorInset},
				core.Text{Content: "关于设置", Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
				core.Text{Content: "· 设置写入后端 data/settings.json，保存即生效，无需重启守护进程。", Style: core.Style{FontSize: 12, LineHeight: 18, Color: core.ColorTextMuted}},
				core.Text{Content: "· 管理员密码只写不回显，留空不会覆盖现有密码。", Style: core.Style{FontSize: 12, LineHeight: 18, Color: core.ColorTextMuted}},
				core.Text{Content: "· 修改监听地址或端口后，需要重启 Vigil 服务端进程后生效。", Style: core.Style{FontSize: 12, LineHeight: 18, Color: core.ColorTextMuted}},
				core.Text{ContentFunc: func() string {
					if s.settings.Get().AdminPasswordSet {
						return "· 当前已设置管理员密码。"
					}
					return "· 当前尚未设置管理员密码（锁定功能需先设置密码）。"
				}, Style: core.Style{FontSize: 12, LineHeight: 18, Color: core.ColorTextMuted}},
			),
		)),
	}

	return dialog.Root{
		Label: "设置",
		Open:  func() bool { return s.settingsOpen.Get() },
		OnOpenChange: func(open bool, _ *primitive.Details) {
			s.settingsOpen.Set(open)
		},
		Children: []core.Node{
			dialog.Backdrop{View: core.View{Style: core.Style{Background: core.RGBA(0x020617, 0.58)}}},
			dialog.Content{View: core.View{
				TestID: "settings-dialog",
				Style: core.Style{
					Width: core.Pt(880), Height: core.Pt(660), Direction: core.Column,
					Background: core.ColorSurface, BorderWidth: 1, BorderColor: core.ColorBorder,
					CornerRadius: 18, Overflow: core.Hidden,
					Shadows: []core.BoxShadow{{Color: core.RGBA(0x000000, 0.4), Offset: core.Point{Y: 20}, Blur: 60}},
				},
				Children: []core.Node{
					// header
					core.HStack(core.Style{Gap: 12, Padding: core.Symmetric(16, 20)},
						iconBox(lucide.Settings, core.ColorAccent, core.ColorAccent.WithAlpha(0.14), 36),
						core.VStack(core.Style{Gap: 2, FlexGrow: 1},
							dialog.Title{View: core.View{Children: []core.Node{
								core.Text{Content: "策略与采样设置", Style: core.Style{FontSize: 16, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
							}}},
							dialog.Description{View: core.View{Children: []core.Node{
								core.Text{Content: "参数保存后即时生效；阈值需满足 预测 < 深度 < 紧急", Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
							}}},
						),
						dialog.Close{View: core.View{
							Role: core.RoleButton, Label: "关闭设置",
							Style:    core.Style{Padding: core.All(7), CornerRadius: 8, Hover: &core.Style{Background: core.ColorSurfaceHover}},
							Children: []core.Node{core.Icon{SVG: lucide.X(), Style: core.Style{Width: core.Pt(16), Height: core.Pt(16), Color: core.ColorTextMuted}}},
						}},
					),
					divider(),
					// tabs + form
					core.View{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Symmetric(14, 20)},
						Children: []core.Node{
							tabBar("设置分区", func() string { return s.settingsTab.Get() }, func(v string) { s.settingsTab.Set(v) }, tabsDef, panels),
						},
					},
					divider(),
					// footer
					core.HStack(core.Style{Gap: 10, Padding: core.Symmetric(12, 20), AlignItems: core.AlignCenter},
						core.Text{ContentFunc: func() string { return s.settingsErr.Get() }, Style: core.Style{FontSize: 12, Color: core.ColorDanger, FlexGrow: 1, MinWidth: core.Pt(80)}, MaxLines: 2},
						nsgoui.Button{Text: "恢复默认", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TestID: "settings-reset",
							Disabled: func() bool { return s.settingsSaving.Get() },
							OnPress:  s.askResetSettings},
						nsgoui.Button{Text: "取消", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "settings-cancel",
							Disabled: func() bool { return s.settingsSaving.Get() },
							OnPress:  func() { s.settingsOpen.Set(false) }},
						nsgoui.Button{Text: "保存并生效", Variant: ui.ButtonPrimary, Size: ui.SizeSmall, TestID: "settings-save",
							Busy:    func() bool { return s.settingsSaving.Get() },
							OnPress: s.saveSettings},
					),
				},
			}},
		},
	}
}

func (s *Store) settingsScroll(children ...core.Node) core.Node {
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
		Children: []core.Node{
			core.VStack(core.Style{Gap: 2, Padding: core.Edges{Right: 8, Bottom: 8}}, children...),
		},
	}
}

func (s *Store) fieldRow(label, desc, key, unit string) core.Node {
	return core.HStack(core.Style{Gap: 14, AlignItems: core.AlignCenter, Padding: core.Edges{Top: 7, Bottom: 7}},
		core.VStack(core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
			core.Text{Content: label, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
			core.Text{Content: desc, Style: core.Style{FontSize: 11.5, LineHeight: 16, Color: core.ColorTextMuted}, MaxLines: 2},
		),
		core.VStack(core.Style{Gap: 3, Width: core.Pt(180), AlignItems: core.AlignEnd},
			nsgoui.Input{
				Label: label, TestID: "set-" + key,
				Value:    func() string { return s.draftVal(key) },
				OnChange: func(v string) { s.setDraft(key, v) },
				Invalid:  func() bool { return s.validateDraft(key) != "" },
				Style:    core.Style{Height: core.Pt(32), FontSize: 13, Width: core.Pct(100)},
			},
			core.Show{
				When: func() bool { return s.validateDraft(key) != "" },
				Then: func(*core.Scope) core.Node {
					return core.Text{ContentFunc: func() string { return s.validateDraft(key) }, Style: core.Style{FontSize: 11, Color: core.ColorDanger}}
				},
			},
		),
		core.View{Style: core.Style{Width: core.Pt(44)},
			Children: []core.Node{core.Text{Content: unit, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}}},
		},
	)
}

func (s *Store) switchRow(label, desc, key string) core.Node {
	return core.HStack(core.Style{Gap: 14, AlignItems: core.AlignCenter, Padding: core.Edges{Top: 8, Bottom: 8}},
		core.VStack(core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
			core.Text{Content: label, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
			core.Text{Content: desc, Style: core.Style{FontSize: 11.5, LineHeight: 16, Color: core.ColorTextMuted}},
		),
		nsgoui.Switch{
			Label: label, TestID: "set-" + key,
			Checked:  func() bool { return s.draftFlag(key) },
			OnChange: func(v bool) { s.setDraftFlag(key, v) },
		},
	)
}

// ---- remote hosts tab ----

func (s *Store) remoteHostNodes(cx *core.Scope) []core.Node {
	st := s.remoteHosts.Get()
	if !st.Available {
		msg := st.Error
		if msg == "" {
			msg = "远程采集服务不可用"
		}
		dir := st.EnvFile
		if dir == "" {
			dir = `data/remote.env`
		}
		return []core.Node{core.View{
			Style: core.Style{Gap: 4, Padding: core.Symmetric(12, 14), CornerRadius: 12, Background: core.ColorDanger.WithAlpha(0.10), BorderWidth: 1, BorderColor: core.ColorDanger.WithAlpha(0.35)},
			Children: []core.Node{
				core.Text{Content: "远程采集服务不可用：" + msg, Style: core.Style{FontSize: 12.5, Color: core.ColorDanger}},
				core.Text{Content: "请确认已安装 paramiko 且 " + dir + " 可读；也可在服务端日志中查看详细原因。", Style: core.Style{FontSize: 11.5, LineHeight: 17, Color: core.ColorTextMuted}},
			},
		}}
	}
	if len(st.Hosts) == 0 {
		return []core.Node{emptyState("remote.env 中没有启用的远程 Linux 主机")}
	}
	out := make([]core.Node, 0, len(st.Hosts)+len(st.Problems))
	for _, h := range st.Hosts {
		out = append(out, s.remoteHostRow(h))
	}
	for _, prob := range st.Problems {
		out = append(out, core.Text{Content: "配置提示：" + prob, Style: core.Style{FontSize: 11, Color: core.ColorWarning}})
	}
	return out
}

func (s *Store) remoteHostRow(h RemoteHost) core.Node {
	busy := func() bool { return s.remoteBusy.Get() == h.ShortID }
	status := "离线"
	if !h.Enabled {
		status = "已停用"
	} else if h.Online {
		status = "在线"
	}
	line2 := ""
	if h.Note != "" {
		line2 = h.Note + " · "
	}
	line2 += fmt.Sprintf("%s@%s:%d", h.User, h.Host, h.Port)
	if h.Platform != "" {
		line2 += " · " + h.Platform
	}
	if !h.Enabled {
		line2 = "Vigil 侧已停用 · " + line2
	} else if !h.Online && h.LastError != "" {
		line2 = "采集失败：" + h.LastError
	}
	metrics := "暂无采样"
	if h.Latest != nil {
		metrics = fmt.Sprintf("CPU %.1f%% · 内存 %.1f%%", h.Latest.CPUPct, h.Latest.MemPct)
	}
	lat := ""
	if h.LatencyMs != nil {
		lat = fmt.Sprintf(" · %d ms", *h.LatencyMs)
	}
	return core.HStack(core.Style{Gap: 10, Padding: core.Symmetric(8, 10), CornerRadius: 10, Background: ui.ColorInset, BorderWidth: 1, BorderColor: core.ColorBorder, AlignItems: core.AlignCenter},
		core.View{
			TestID: "remote-row-" + h.ShortID,
			StyleFunc: func() core.Style {
				col := core.ColorWarning
				if !h.Enabled {
					col = core.ColorTextMuted
				} else if busy() {
					col = core.ColorAccent
				} else if h.Online {
					col = core.ColorSuccess
				}
				return core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, Background: col, FlexShrink: core.NoShrink}
			},
		},
		core.VStack(core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
			core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
				core.Text{Content: h.Name, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}, MaxLines: 1},
				core.Show{When: func() bool { return h.Group != "" }, Then: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{Padding: core.Symmetric(1, 6), CornerRadius: 6, Background: core.ColorSurface}, Children: []core.Node{
						core.Text{Content: h.Group, Style: core.Style{FontSize: 10.5, Color: core.ColorTextMuted}},
					}}
				}},
				core.Text{ContentFunc: func() string {
					if busy() {
						return "采集中…"
					}
					return status
				}, StyleFunc: func() core.Style {
					col := core.ColorTextMuted
					if h.Enabled && h.Online {
						col = core.ColorSuccess
					} else if h.Enabled {
						col = core.ColorWarning
					}
					return core.Style{FontSize: 11, Color: col}
				}},
			),
			core.Text{Content: line2, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}, MaxLines: 1},
		),
		core.VStack(core.Style{Gap: 2, AlignItems: core.AlignEnd, FlexShrink: core.NoShrink},
			core.Text{Content: metrics, Style: core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: core.ColorText, FontVariant: core.FontTabularNums, WhiteSpace: core.WhiteSpaceNoWrap}},
			core.Text{Content: "SSH 只读采集" + lat, Style: core.Style{FontSize: 10.5, Color: core.ColorTextMuted, WhiteSpace: core.WhiteSpaceNoWrap}},
		),
		nsgoui.Switch{
			Label:    "启用 " + h.Name,
			TestID:   "remote-toggle-" + h.ShortID,
			Size:     ui.SizeSmall,
			Checked:  func() bool { return h.Enabled },
			OnChange: func(v bool) { s.toggleRemoteHost(h.ShortID, v) },
		},
		nsgoui.Button{Text: "采集", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "remote-collect-" + h.ShortID,
			Busy:    busy,
			OnPress: func() { s.collectRemoteNow(h.ShortID) }},
	)
}
