/* ============================================================
   Vigil 前端逻辑
   - REST 拉取 + SSE 实时推送
   - ECharts 趋势 / 原生 DOM 仪表与排行
   ============================================================ */
(function () {
  "use strict";

  var API = "";                       // 同源
  var state = {
    metric: "mem_pct",
    window: "1h",
    procSort: "mem",
    hostId: "",
    hosts: [],
    settings: null,
    trendChart: null,
    lastSeries: null,
    connected: false,
    pyReady: false,
    view: "overview",
    paused: false,
    locked: false,
    es: null,
    timers: [],
  };

  // ---------------- 工具 ----------------
  function $(id) { return document.getElementById(id); }

  function qs(params) {
    var parts = [];
    Object.keys(params || {}).forEach(function (k) {
      if (params[k] !== undefined && params[k] !== null && params[k] !== "") {
        parts.push(encodeURIComponent(k) + "=" + encodeURIComponent(params[k]));
      }
    });
    return parts.length ? ("?" + parts.join("&")) : "";
  }

  function fmtBytes(n) {
    if (!n && n !== 0) return "--";
    var u = ["B", "KB", "MB", "GB", "TB"];
    var i = 0, v = Number(n);
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
    return (v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(1)) + " " + u[i];
  }

  function fmtRate(n) {
    if (!n && n !== 0) return "--";
    var u = ["B/s", "KB/s", "MB/s", "GB/s"];
    var i = 0, v = Number(n);
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
    return v.toFixed(i === 0 ? 0 : 1) + " " + u[i];
  }

  function fmtMin(sec) {
    if (!sec && sec !== 0) return "--";
    var m = Math.floor(sec / 60);
    return m + " 分";
  }

  function fmtTime(ts) {
    if (!ts) return "--";
    return new Date(ts * 1000).toLocaleTimeString("zh-CN", { hour12: false });
  }

  function fmtDateTime(ts) {
    if (!ts) return "--";
    return new Date(ts * 1000).toLocaleString("zh-CN", { hour12: false });
  }

  function fmtDur(sec) {
    if (!sec && sec !== 0) return "--";
    sec = Math.max(0, Number(sec) || 0);
    if (sec >= 3600) return Math.floor(sec / 3600) + " 时 " + Math.floor((sec % 3600) / 60) + " 分";
    if (sec >= 60) return Math.floor(sec / 60) + " 分 " + Math.floor(sec % 60) + " 秒";
    return Math.round(sec) + " 秒";
  }

  function todayStr(offsetDays) {
    var d = new Date();
    if (offsetDays) d.setDate(d.getDate() + offsetDays);
    var m = String(d.getMonth() + 1).padStart(2, "0");
    var day = String(d.getDate()).padStart(2, "0");
    return d.getFullYear() + "-" + m + "-" + day;
  }

  function fmtUptime(sec) {
    if (!sec) return "--";
    var d = Math.floor(sec / 86400);
    var h = Math.floor((sec % 86400) / 3600);
    var m = Math.floor((sec % 3600) / 60);
    if (d > 0) return d + " 天 " + h + " 小时";
    if (h > 0) return h + " 小时 " + m + " 分";
    return m + " 分";
  }

  function api(path, opts) {
    var o = Object.assign({ credentials: "same-origin" }, opts || {});
    return fetch(API + path, o).then(function (r) {
      if (r.status === 423) {
        enterLocked();
        var le = new Error("LOCKED");
        le.code = "LOCKED";
        throw le;
      }
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    });
  }

  // ---------------- 主题 ----------------
  function isLight() {
    return document.documentElement.getAttribute("data-theme") === "light";
  }

  function chartTheme() {
    if (isLight()) {
      return {
        axisText: "#5d6f8c", axisLine: "rgba(30,60,110,.22)", split: "rgba(30,70,130,.10)",
        legend: "#4a5d7a", pointer: "rgba(47,111,224,.45)",
        tooltipBg: "rgba(255,255,255,.98)", tooltipBorder: "rgba(30,60,110,.18)", tooltipText: "#1a2b47"
      };
    }
    return {
      axisText: "#607296", axisLine: "rgba(120,160,220,.18)", split: "rgba(120,160,220,.08)",
      legend: "#8fa3c4", pointer: "rgba(120,190,255,.45)",
      tooltipBg: "rgba(18,27,45,.96)", tooltipBorder: "rgba(120,160,220,.25)", tooltipText: "#e8eefb"
    };
  }

  function syncThemeUI() {
    var b = $("btnTheme");
    if (b) {
      b.title = isLight() ? "切换为深色主题" : "切换为亮色主题";
      b.setAttribute("aria-label", b.title);
    }
    var t = document.querySelector('meta[name="theme-color"]');
    if (t) t.setAttribute("content", isLight() ? "#f4f8fe" : "#070b14");
  }

  function setTheme(light, persist) {
    if (light) document.documentElement.setAttribute("data-theme", "light");
    else document.documentElement.removeAttribute("data-theme");
    if (persist !== false) {
      try { localStorage.setItem("vigil_theme", light ? "light" : "dark"); } catch (e) { /* ignore */ }
    }
    syncThemeUI();
    refreshChartsTheme();
  }

  function refreshChartsTheme() {
    if (state.trendChart) {
      state.trendChart.setOption(baseOption(), true);
      if (state.lastSeries) applySeries(state.lastSeries);
      else loadSeries();
    }
    if (window.VigilViews && window.VigilViews.refreshTheme) {
      window.VigilViews.refreshTheme();
    }
  }

  // ---------------- 锁定 ----------------
  function enterLocked() {
    if (state.locked) return;
    state.locked = true;
    if (state.es) { try { state.es.close(); } catch (e) { /* ignore */ } state.es = null; }
    state.timers.forEach(function (t) { clearInterval(t); });
    state.timers = [];
    if (window.VigilViews && window.VigilViews.pause) window.VigilViews.pause();
    var m = $("settingsModal"); if (m) m.hidden = true;
    var db = $("drawer"); if (db) db.hidden = true;
    var bac = $("drawerBackdrop"); if (bac) bac.hidden = true;
    document.body.classList.add("is-locked");
    var ls = $("lockScreen");
    if (ls) ls.hidden = false;
    document.title = "已锁定 · Vigil";
    var inp = $("lockPassword");
    if (inp) setTimeout(function () { try { inp.focus(); } catch (e) { /* ignore */ } }, 60);
  }

  var toastTimer = null;
  function toast(msg, kind) {
    var el = $("toast");
    el.textContent = msg;
    el.className = "toast show" + (kind ? " " + kind : "");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { el.className = "toast"; }, 2600);
  }

  // ---------------- 仪表 ----------------
  function setGauge(pct, level) {
    var p = Math.max(0, Math.min(100, Number(pct) || 0));
    var circ = 2 * Math.PI * 78;
    var ring = $("ringValue");
    ring.style.strokeDasharray = circ;
    ring.style.strokeDashoffset = circ - (circ * p / 100);

    var num = $("memPct");
    num.textContent = p.toFixed(0) + "%";
    num.className = "gauge-num" + (level === "warn" || level === "danger" ? " " + level : "");

    var colors = { good: ["#3ddc97", "#35c8f0"], watch: ["#35c8f0", "#4d8bff"], warn: ["#ffa23a", "#ff7d3c"], danger: ["#ff5d6c", "#ff8a3c"] };
    var c = colors[level] || colors.good;
    var grad = document.querySelector("#ringGrad");
    if (grad) {
      grad.children[0].setAttribute("stop-color", c[0]);
      grad.children[1].setAttribute("stop-color", c[1]);
    }
  }

  function renderOverview(o) {
    var g = o.gauge || {};
    var sys = o.system || {};
    setGauge(g.mem_pct, g.level);

    $("memAvail").textContent = fmtBytes(g.mem_available);
    $("memTotal").textContent = fmtBytes(g.mem_total);
    var adv = $("memAdvice");
    adv.textContent = g.advice || "--";
    adv.className = "gauge-status " + (g.level || "good");

    // 顶部状态
    var pill = $("statusPill"), txt = $("statusText");
    var ps = (o.policy && o.policy.state) || {};
    pill.setAttribute("data-state", ps.state || "unknown");
    if (!state.connected) {
      pill.className = "status-pill off";
      txt.textContent = "守护服务未连接";
    } else if (ps.state === "healthy") {
      pill.className = "status-pill";
      txt.textContent = "智能守护运行中";
    } else if (ps.state === "cooldown") {
      pill.className = "status-pill warn";
      txt.textContent = "冷却中 · " + (ps.reason || "");
    } else if (ps.state === "acted") {
      pill.className = "status-pill warn";
      txt.textContent = "已执行清理 · " + (ps.reason || "");
    } else if (ps.state === "watch") {
      pill.className = "status-pill warn";
      txt.textContent = "观察模式 · " + (ps.reason || "");
    } else if (ps.state === "off") {
      pill.className = "status-pill off";
      txt.textContent = "自动守护已关闭";
    } else if (ps.state === "idle") {
      pill.className = "status-pill warn";
      txt.textContent = "守护服务启动中…";
    } else {
      pill.className = "status-pill off";
      txt.textContent = "守护状态未知";
    }

    // 策略说明
    var pset = (o.policy && o.policy.settings) || {};
    if (pset.deep_threshold_pct !== undefined) {
      $("ruleDeep").textContent = pset.deep_threshold_pct;
      $("rulePredict").textContent = pset.predict_threshold_pct;
      $("ruleEmergency").textContent = pset.emergency_threshold_pct;
      $("ruleDeepCd").textContent = pset.deep_cooldown_min;
      $("ruleLightCd").textContent = pset.light_cooldown_min;
      $("ruleEmergCd").textContent = pset.emergency_cooldown_min;
    }
    var policyState = $("modalPolicyState");
    if (policyState) policyState.textContent = ps.reason ? ("策略：" + ps.reason) : "等待策略状态…";
    state.policyState = ps.reason || "";
    var guardRow = $("guardRow");
    if (guardRow) guardRow.title = ps.reason ? ("当前策略：" + ps.reason) : "策略详情见右上角设置";

    // 自动守护开关
    var auto = $("autoGuard");
    if (auto.checked !== !!pset.auto_guard) auto.checked = !!pset.auto_guard;
    $("guardState").textContent = pset.auto_guard ? "已启用 · 智能分层守护" : "已关闭 · 仅手动触发";

    // 上次手动清理
    var lm = o.last_manual_clean;
    if (lm) {
      var when = new Date(lm.ts * 1000).toLocaleString("zh-CN", { hour12: false });
      var what = lm.action === "standby_purge"
        ? "修剪 Standby 缓存"
        : "回收 " + fmtBytes(lm.reclaimed) + " / " + (lm.count || 0) + " 个进程";
      $("lastManual").textContent = when + " · " + what;
    } else {
      $("lastManual").textContent = "暂无记录";
    }

    // 系统概览
    $("mCpu").textContent = (sys.cpu_pct || 0).toFixed(0) + "%";
    $("barCpu").style.width = Math.min(100, sys.cpu_pct || 0) + "%";
    $("mCommit").textContent = (sys.commit_pct || 0).toFixed(0) + "%";
    $("barCommit").style.width = Math.min(100, sys.commit_pct || 0) + "%";
    $("mDisk").textContent = (sys.disk_pct || 0).toFixed(0) + "%";
    $("barDisk").style.width = Math.min(100, sys.disk_pct || 0) + "%";
    $("mCache").textContent = fmtBytes(sys.cache_bytes || 0);
    $("barCache").style.width = Math.min(100, (sys.cache_bytes || 0) / (1024 * 1024 * 1024) * 100) + "%";
    $("mNet").textContent = fmtRate(sys.net_recv_bps || 0);
    $("barNet").style.width = Math.min(100, (sys.net_recv_bps || 0) / (1024 * 1024) * 100) + "%";
    $("mHandles").textContent = (sys.handle_count || 0) + " / " + (sys.net_conns || 0);
    $("barHandles").style.width = Math.min(100, (sys.handle_count || 0) / 60000 * 100) + "%";

    var info = (o.host && o.host.info) || {};
    $("hostLine").textContent = (info.hostname || "-") + " · " + (info.system || "-") + " " + (info.release || "") +
      " · " + (info.cpu_cores || 0) + " 逻辑核 · " + fmtBytes(info.total_memory) + " 内存 · " +
      (sys.procs_total || 0) + " 进程 · 监听 " + (sys.net_conns || 0) + " 端口 · 运行时长 " +
      fmtUptime(sys.uptime_sec || 0);
    $("footHost").textContent = (o.host && o.host.name) || "-";
    var aboutHost = $("aboutHost");
    if (aboutHost) {
      aboutHost.textContent = ((o.host && o.host.name) || "-") + " / " + ((o.host && o.host.id) || "-");
    }
    $("footStatus").textContent = "采样间隔 " + (pset.interval_sec || 2) + "s · SQLite 落库中";
    $("footDb").textContent = "SQLite · 保留 " + (state.settings ? state.settings.sample_retention_days : 7) + " 天";
    $("gaugeHint").textContent = "每 " + (pset.interval_sec || 2) + " 秒刷新 · 物理内存";

    renderProcesses(o.processes || []);
    renderApps(o.apps || {});
  }

  // ---------------- 进程榜 ----------------
  var PROC_COLORS = ["#4d8bff", "#35c8f0", "#ffa23a", "#a78bfa", "#8fa3c4"];
  function renderProcesses(list) {
    var box = $("procList");
    if (!list.length) { box.innerHTML = '<div class="rule-line dim">暂无进程数据</div>'; return; }

    var sort = state.procSort;
    var rows = list.slice();
    if (sort === "cpu") rows.sort(function (a, b) { return (b.cpu_pct || 0) - (a.cpu_pct || 0); });
    else rows.sort(function (a, b) { return (b.mem_rss || 0) - (a.mem_rss || 0); });

    var max = 0;
    rows.forEach(function (p) { max = Math.max(max, sort === "cpu" ? (p.cpu_pct || 0) : (p.mem_rss || 0)); });
    if (max <= 0) max = 1;

    var html = rows.slice(0, 7).map(function (p, i) {
      var val = sort === "cpu" ? (p.cpu_pct || 0) : (p.mem_rss || 0);
      var txt = sort === "cpu" ? (val.toFixed(1) + "%") : fmtBytes(val);
      var pct = Math.max(4, Math.round(val / max * 100));
      var cls = "c" + Math.min(i + 1, 5);
      var sub = "";
      if (p.parent_name) sub = "<small>" + escapeHtml(p.parent_name) + "</small>";
      else if (p.username) sub = "<small>" + escapeHtml(p.username) + "</small>";
      return '<div class="proc-item">' +
        '<div class="proc-rank r' + Math.min(i + 1, 5) + '">' + (i + 1) + '</div>' +
        '<div class="proc-name" title="' + escapeHtml(p.name) + '">' + escapeHtml(p.name) + sub + '</div>' +
        '<div class="proc-bar"><i style="width:' + pct + '%;background:' + PROC_COLORS[Math.min(i, 4)] + '"></i></div>' +
        '<div class="proc-val ' + cls + '">' + txt + '</div>' +
        '</div>';
    }).join("");
    box.innerHTML = html;
  }

  function escapeHtml(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }

  // ---------------- 应用使用时长 ----------------
  function renderApps(apps) {
    var cur = apps.current || {};
    $("appCurrentText").textContent = cur.app
      ? ("当前前台：" + cur.app + (cur.title ? " · " + cur.title.slice(0, 40) : ""))
      : "未检测到前台窗口";

    var list = apps.today || [];
    var box = $("appList");
    if (!list.length) { box.innerHTML = '<span class="app-empty">今日暂无前台使用记录</span>'; return; }
    box.innerHTML = list.slice(0, 10).map(function (a) {
      return '<span class="app-chip"><b>' + escapeHtml(a.app_name || a.app_key) + '</b>' +
        '<span class="v">' + fmtMin(a.seconds) + '</span></span>';
    }).join("");
  }

  // ---------------- 最近事件 / 监听端口 ----------------
  function renderEvents(events) {
    var box = $("eventList");
    if (!box) return;
    if (!events.length) { box.innerHTML = '<div class="app-empty">暂无事件</div>'; return; }
    box.innerHTML = events.slice(0, 8).map(function (e) {
      var t = new Date(e.ts * 1000).toLocaleTimeString("zh-CN", { hour12: false });
      return '<div class="event-item ' + escapeHtml(e.level || "info") + '">' +
        '<span class="ev-dot"></span>' +
        '<span class="ev-title" title="' + escapeHtml(e.title) + '">' + escapeHtml(e.title) + '</span>' +
        '<span class="ev-time">' + t + '</span></div>';
    }).join("");
  }

  function renderPorts(ports) {
    var box = $("portList");
    if (!box) return;
    var seen = {}, out = [];
    (ports || []).forEach(function (p) {
      if (seen[p.port]) return;
      seen[p.port] = 1;
      out.push(p);
    });
    state.portCount = out.length;
    var meta = $("infoMeta");
    if (meta && $("pane-ports") && !$("pane-ports").hidden) {
      meta.textContent = "本机对外服务快照（" + out.length + " 个端口）";
    }
    if (!out.length) { box.innerHTML = '<div class="app-empty">暂无端口数据</div>'; return; }
    box.innerHTML = out.slice(0, 16).map(function (p) {
      return '<span class="port-chip"><b>' + p.port + '</b><span class="pn">' +
        escapeHtml(p.name || "") + '</span></span>';
    }).join("");
  }

  function loadSideData() {
    api("/api/events?limit=4" + (state.hostId ? "&host_id=" + encodeURIComponent(state.hostId) : ""))
      .then(function (r) { renderEvents(r.events || []); })
      .catch(function () { });
    api("/api/ports?limit=200" + (state.hostId ? "&host_id=" + encodeURIComponent(state.hostId) : ""))
      .then(function (r) { renderPorts(r.ports || []); })
      .catch(function () { });
  }

  // ---------------- 趋势图 ----------------
  function initChart() {
    var el = $("trendChart");
    state.trendChart = echarts.init(el, null, { renderer: "canvas" });
    state.trendChart.setOption(baseOption());
    window.addEventListener("resize", function () { state.trendChart.resize(); });
    if (window.ResizeObserver) {
      new ResizeObserver(function () { if (state.trendChart) state.trendChart.resize(); }).observe(el);
    }
  }

  function baseOption() {
    var ct = chartTheme();
    return {
      backgroundColor: "transparent",
      grid: { left: 46, right: 18, top: 18, bottom: 26 },
      tooltip: {
        trigger: "axis",
        backgroundColor: ct.tooltipBg,
        borderColor: ct.tooltipBorder,
        textStyle: { color: ct.tooltipText, fontSize: 12 },
        axisPointer: { type: "line", lineStyle: { color: ct.pointer } },
        formatter: function (ps) {
          var p = ps[0];
          var d = new Date(p.value[0]);
          var val = state.metric === "mem_pct" || state.metric === "cpu_pct" || state.metric === "disk_pct"
            ? Number(p.value[1]).toFixed(1) + "%"
            : fmtRate(p.value[1]);
          return d.toLocaleString("zh-CN", { hour12: false }) + "<br/>" + val;
        }
      },
      xAxis: {
        type: "time",
        boundaryGap: false,
        axisLine: { lineStyle: { color: ct.axisLine } },
        axisLabel: { color: ct.axisText, fontSize: 10.5, hideOverlap: true },
        splitLine: { show: false }
      },
      yAxis: {
        type: "value",
        min: 0,
        max: function (v) { return Math.max(100, v.max + 10); },
        axisLine: { show: false },
        axisTick: { show: false },
        axisLabel: {
          color: ct.axisText, fontSize: 10.5,
          formatter: function (v) {
            if (state.metric === "net_recv_bps" || state.metric === "net_sent_bps") return fmtRate(v);
            return v + "%";
          }
        },
        splitLine: { lineStyle: { color: ct.split } }
      },
      series: [{
        name: "load",
        type: "line",
        smooth: 0.28,
        showSymbol: false,
        symbolSize: 7,
        lineStyle: { width: 2.2, color: "#3ddc97", shadowColor: "rgba(61,220,151,.45)", shadowBlur: 10 },
        itemStyle: { color: "#3ddc97" },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: "rgba(61,220,151,.30)" },
            { offset: 1, color: "rgba(61,220,151,0)" }
          ])
        },
        markLine: {
          silent: true, symbol: "none",
          data: [
            { yAxis: 88, lineStyle: { color: "#ffa23a", type: "dashed", width: 1.2 }, label: { formatter: "预警 88%", color: "#ffa23a", fontSize: 10, position: "insideEndTop" } },
            { yAxis: 95, lineStyle: { color: "#ff5d6c", type: "dashed", width: 1.2 }, label: { formatter: "深度 95%", color: "#ff5d6c", fontSize: 10, position: "insideEndTop" } }
          ]
        },
        data: []
      }]
    };
  }

  function applySeries(series) {
    if (!state.trendChart) return;
    var s = state.trendChart.getOption().series[0];
    var isPct = !!PCT_METRICS[state.metric];
    var color = state.metric === "cpu_pct" ? "#4d8bff"
      : state.metric === "disk_pct" ? "#a78bfa"
        : state.metric === "commit_pct" ? "#ffa23a"
          : state.metric.indexOf("net") === 0 ? "#35c8f0" : "#3ddc97";

    // API returns Unix timestamps in seconds; ECharts' time axis expects milliseconds.
    s.data = (series.points || []).map(function (p) { return [p[0] * 1000, p[1]]; });
    s.lineStyle.color = color;
    s.itemStyle.color = color;
    s.areaStyle.color = new echarts.graphic.LinearGradient(0, 0, 0, 1, [
      { offset: 0, color: hexA(color, 0.30) },
      { offset: 1, color: hexA(color, 0) }
    ]);
    s.markLine.data = isPct && state.metric === "mem_pct"
      ? [
        { yAxis: 88, lineStyle: { color: "#ffa23a", type: "dashed", width: 1.2 }, label: { formatter: "预警 88%", color: "#ffa23a", fontSize: 10, position: "insideStartTop", distance: 7 } },
        { yAxis: 95, lineStyle: { color: "#ff5d6c", type: "dashed", width: 1.2 }, label: { formatter: "深度 95%", color: "#ff5d6c", fontSize: 10, position: "insideEndTop", distance: 2 } }
      ]
      : [];

    state.trendChart.setOption({ series: [s] });
    state.lastSeries = series;
  }

  function hexA(hex, a) {
    var r = parseInt(hex.slice(1, 3), 16), g = parseInt(hex.slice(3, 5), 16), b = parseInt(hex.slice(5, 7), 16);
    return "rgba(" + r + "," + g + "," + b + "," + a + ")";
  }

  var METRIC_LABEL = { mem_pct: "内存占用趋势", cpu_pct: "CPU 占用趋势", disk_pct: "磁盘占用趋势", net_recv_bps: "网络下行趋势", commit_pct: "提交内存趋势" };
  var METRIC_SUB = {
    mem_pct: "虚线为预警/深度清理阈值",
    cpu_pct: "整机 CPU 使用率",
    disk_pct: "系统盘使用率",
    net_recv_bps: "网卡下行速率",
    commit_pct: "已提交内存 / 提交上限（含页面文件）"
  };
  var PCT_METRICS = { mem_pct: 1, cpu_pct: 1, disk_pct: 1, commit_pct: 1 };

  function loadSeries() {
    return api("/api/series" + qs({ metric: state.metric, window: state.window, host_id: state.hostId }))
      .then(function (s) {
        applySeries(s);
        $("chartTitle").textContent = METRIC_LABEL[state.metric] || "趋势";
        var head = document.querySelector("#trendChart").closest(".card").querySelector(".card-head p");
        if (head) head.textContent = METRIC_SUB[state.metric] + " · 共 " + s.count + " 个采样点";
      })
      .catch(function () { /* 静默 */ });
  }

  // ---------------- 主机列表 ----------------
  function loadHosts() {
    return api("/api/hosts").then(function (h) {
      state.hosts = h.hosts || [];
      var sel = $("hostSelect");
      sel.innerHTML = "";
      state.hosts.forEach(function (x) {
        var o = document.createElement("option");
        o.value = x.id;
        o.textContent = x.name || x.id;
        if (x.id === (state.hostId || h.current)) o.selected = true;
        sel.appendChild(o);
      });
      sel.style.display = state.hosts.length > 1 ? "inline-block" : "none";
    }).catch(function () { /* 静默 */ });
  }

  // ---------------- 数据加载 ----------------
  function loadOverview() {
    return api("/api/overview" + qs({ host_id: state.hostId }))
      .then(function (o) {
        state.connected = true;
        renderOverview(o);
      })
      .catch(function (e) {
        state.connected = false;
        var pill = $("statusPill"), txt = $("statusText");
        pill.className = "status-pill off";
        txt.textContent = "守护服务未连接";
        $("footStatus").textContent = "连接失败: " + e.message;
      });
  }

  function loadSettings() {
    return api("/api/settings").then(function (s) {
      state.settings = s.settings;
      var st = s.settings;
      $("autoGuard").checked = !!st.auto_guard;
      $("autoGuardModal").checked = !!st.auto_guard;
      $("deepThreshold").value = st.deep_threshold_pct;
      $("predictThreshold").value = st.predict_threshold_pct;
      $("deepCooldown").value = st.deep_cooldown_min;
      $("lightCooldown").value = st.light_cooldown_min;
      $("emergencyThreshold").value = st.emergency_threshold_pct;
      $("emergencyCooldown").value = st.emergency_cooldown_min;
      $("predictBusy").checked = !!st.predict_only_when_busy;
      $("standbyTrim").checked = !!st.standby_purge_enabled;
      $("portsSnapshot").checked = st.ports_snapshot !== false;
      $("intervalSec").value = st.interval_sec;
      $("cpuGate").value = st.cleanup_cpu_gate_pct;
      $("retentionDays").value = st.sample_retention_days;
      $("protectedProcs").value = st.protected_processes || "";
      var ap = $("adminPassword");
      if (ap) ap.value = "";
      syncSliders();
    });
  }

  function syncSliders() {
    var map = [
      ["deepThreshold", "valDeep", function (v) { return v + "%"; }, "#ffa23a"],
      ["predictThreshold", "valPredict", function (v) { return v + "%"; }, "#ffa23a"],
      ["deepCooldown", "valDeepCd", function (v) { return v + " 分钟"; }, "#4d8bff"],
      ["lightCooldown", "valLightCd", function (v) { return v + " 分钟"; }, "#3ddc97"],
      ["emergencyThreshold", "valEmergency", function (v) { return v + "%"; }, "#ff5d6c"],
      ["emergencyCooldown", "valEmergCd", function (v) { return v + " 分钟"; }, "#ff5d6c"]
    ];
    map.forEach(function (m) {
      var input = $(m[0]), out = $(m[1]);
      if (!input || !out) return;
      var min = Number(input.min), max = Number(input.max), val = Number(input.value);
      input.style.setProperty("--fill", ((val - min) / (max - min) * 100) + "%");
      input.style.setProperty("--trk", m[3]);
      out.textContent = m[2](val);
      out.style.color = m[3];
    });
  }

  // ---------------- 设置浮窗 ----------------
  var TAB_TITLES = {
    "tab-policy": "智能策略与阈值",
    "tab-behavior": "守护行为",
    "tab-collect": "采集与存储",
    "tab-about": "关于 Vigil"
  };

  function openModal() {
    $("settingsModal").hidden = false;
    $("btnSettings").classList.add("active");
    loadSettings();
    var ps = state.policyState || "";
    $("modalPolicyState").textContent = ps ? ("当前策略：" + ps) : "等待策略状态…";
  }

  function closeModal() {
    $("settingsModal").hidden = true;
    $("btnSettings").classList.remove("active");
  }

  function switchSideTab(paneId) {
    var tabs = document.querySelectorAll(".side-tab");
    Array.prototype.forEach.call(tabs, function (t) {
      t.classList.toggle("on", t.dataset.pane === paneId);
    });
    Array.prototype.forEach.call(document.querySelectorAll(".modal-body .tab-pane"), function (p) {
      p.hidden = p.id !== paneId;
    });
    $("modalTitle").textContent = TAB_TITLES[paneId] || "设置";
  }

  function switchInfoTab(paneId) {
    var btns = document.querySelectorAll("#infoSeg button");
    Array.prototype.forEach.call(btns, function (b) {
      b.classList.toggle("on", b.dataset.pane === paneId);
    });
    $("pane-apps").hidden = paneId !== "pane-apps";
    $("pane-ports").hidden = paneId !== "pane-ports";
    $("infoMeta").textContent = paneId === "pane-ports"
      ? "本机对外服务快照（" + (state.portCount || 0) + " 个端口）"
      : "今日前台应用累计（分钟）";
  }

  function collectSettings() {
    var out = {
      deep_threshold_pct: Number($("deepThreshold").value),
      predict_threshold_pct: Number($("predictThreshold").value),
      deep_cooldown_min: Number($("deepCooldown").value),
      light_cooldown_min: Number($("lightCooldown").value),
      emergency_threshold_pct: Number($("emergencyThreshold").value),
      emergency_cooldown_min: Number($("emergencyCooldown").value),
      auto_guard: $("autoGuard").checked,
      predict_only_when_busy: $("predictBusy").checked,
      standby_purge_enabled: $("standbyTrim").checked,
      ports_snapshot: $("portsSnapshot").checked,
      interval_sec: Number($("intervalSec").value),
      cleanup_cpu_gate_pct: Number($("cpuGate").value),
      sample_retention_days: Number($("retentionDays").value),
      protected_processes: ($("protectedProcs").value || "").trim()
    };
    var ap = $("adminPassword");
    if (ap && ap.value.trim()) out.admin_password = ap.value.trim();
    return out;
  }

  // ---------------- 视图切换 ----------------
  var VIEWS = ["overview", "realtime", "replay", "apps", "diag"];

  function switchView(name) {
    if (VIEWS.indexOf(name) < 0) name = "overview";
    state.view = name;
    Array.prototype.forEach.call(document.querySelectorAll(".rail-item[data-view]"), function (b) {
      b.classList.toggle("on", b.dataset.view === name);
    });
    Array.prototype.forEach.call(document.querySelectorAll(".view"), function (v) {
      v.hidden = v.id !== ("view-" + name);
    });
    if (name === "overview" && state.trendChart) {
      setTimeout(function () { state.trendChart.resize(); }, 30);
    }
    if (window.VigilViews && window.VigilViews.onShow) {
      window.VigilViews.onShow(name);
    }
    if (history.replaceState) {
      try { history.replaceState(null, "", "#" + name); } catch (e) { /* ignore */ }
    }
  }

  // ---------------- 交互 ----------------
  function bindUI() {
    Array.prototype.forEach.call(document.querySelectorAll(".rail-item[data-view]"), function (b) {
      b.addEventListener("click", function () { switchView(this.dataset.view); });
    });
    $("metricSeg").addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      Array.prototype.forEach.call(this.children, function (c) { c.classList.remove("on"); });
      b.classList.add("on");
      state.metric = b.dataset.metric;
      loadSeries();
    });

    $("windowSeg").addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      Array.prototype.forEach.call(this.children, function (c) { c.classList.remove("on"); });
      b.classList.add("on");
      state.window = b.dataset.window;
      loadSeries();
    });

    $("procSeg").addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      Array.prototype.forEach.call(this.children, function (c) { c.classList.remove("on"); });
      b.classList.add("on");
      state.procSort = b.dataset.sort;
      loadOverview();
    });

    ["deepThreshold", "predictThreshold", "deepCooldown", "lightCooldown",
     "emergencyThreshold", "emergencyCooldown"].forEach(function (id) {
      $(id).addEventListener("input", syncSliders);
    });

    $("hostSelect").addEventListener("change", function () {
      state.hostId = this.value;
      loadOverview();
      loadSeries();
      if (window.VigilViews && window.VigilViews.onHostChange) window.VigilViews.onHostChange();
    });

    // 设置浮窗
    $("btnSettings").addEventListener("click", function () {
      if ($("settingsModal").hidden) openModal(); else closeModal();
    });
    $("btnCloseModal").addEventListener("click", closeModal);
    $("btnCancel").addEventListener("click", closeModal);
    $("settingsModal").addEventListener("click", function (e) {
      if (e.target === this) closeModal();
    });
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && !$("settingsModal").hidden) closeModal();
    });
    // 侧边标签
    Array.prototype.forEach.call(document.querySelectorAll(".side-tab"), function (t) {
      t.addEventListener("click", function () { switchSideTab(this.dataset.pane); });
    });
    // 信息标签（应用时长 / 监听端口）
    Array.prototype.forEach.call(document.querySelectorAll("#infoSeg button"), function (b) {
      b.addEventListener("click", function () { switchInfoTab(this.dataset.pane); });
    });
    // 自动清理总开关：左栏与设置浮窗同步
    $("autoGuardModal").addEventListener("change", function () {
      $("autoGuard").checked = this.checked;
      saveAutoGuard(this.checked);
    });

    $("btnSave").addEventListener("click", function () {
      api("/api/settings", {
        method: "PUT", headers: { "Content-Type": "application/json" },
        body: JSON.stringify(collectSettings())
      }).then(function () {
        toast("策略已保存并生效", "ok");
        loadSettings();
        loadOverview();
        closeModal();
      }).catch(function (e) { toast("保存失败: " + e.message, "err"); });
    });

    $("btnReset").addEventListener("click", function () {
      api("/api/settings/reset", { method: "POST" }).then(function () {
        toast("已恢复默认策略", "ok");
        loadSettings();
        loadOverview();
      }).catch(function (e) { toast("重置失败: " + e.message, "err"); });
    });

    $("autoGuard").addEventListener("change", function () {
      $("autoGuardModal").checked = this.checked;
      saveAutoGuard(this.checked);
    });

    function saveAutoGuard(on) {
      api("/api/settings", {
        method: "PUT", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ auto_guard: on })
      }).then(function () {
        toast(on ? "自动守护已启用" : "自动守护已关闭", on ? "ok" : "warn");
        loadOverview();
      }).catch(function (e) { toast("切换失败: " + e.message, "err"); });
    }

    $("btnDeep").addEventListener("click", function () {
      var btn = this; btn.disabled = true;
      toast("正在执行深度清理…", "warn");
      api("/api/actions/deep_clean", { method: "POST" })
        .then(function (r) {
          toast("深度清理完成，已回收 " + r.result.count + " 个进程工作集", "ok");
          loadOverview();
        })
        .catch(function (e) { toast("深度清理失败: " + e.message, "err"); })
        .then(function () { btn.disabled = false; });
    });

    $("btnLight").addEventListener("click", function () {
      var btn = this; btn.disabled = true;
      toast("正在轻量回收…", "warn");
      api("/api/actions/light_recycle", { method: "POST" })
        .then(function (r) {
          toast("轻量回收完成，已回收 " + r.result.count + " 个进程", "ok");
          loadOverview();
        })
        .catch(function (e) { toast("轻量回收失败: " + e.message, "err"); })
        .then(function () { btn.disabled = false; });
    });

    $("btnLog").addEventListener("click", function () {
      if (state.pyReady && window.pywebview && window.pywebview.api) {
        window.pywebview.api.open_log();
      } else {
        window.open("/api/events?limit=50", "_blank");
      }
    });

    $("btnTheme").addEventListener("click", function () {
      setTheme(!isLight());
    });

    $("btnLock").addEventListener("click", function () {
      api("/api/lock", { method: "POST" })
        .then(function () { enterLocked(); })
        .catch(function (e) {
          if (e && e.code !== "LOCKED") toast("锁定失败: " + e.message, "err");
        });
    });
  }

  // ---------------- SSE ----------------
  function connectStream() {
    if (!window.EventSource) return;
    // ?sse=0 可关闭实时推送（无头截图 / 排障用，避免长连接阻塞渲染结束）
    if (/[?&]sse=0/.test(window.location.search)) return;
    var es = new EventSource(API + "/api/stream");
    state.es = es;
    es.onmessage = function (ev) {
      if (state.hostId) return;   // 查看远程主机时，SSE 只代表本机，不覆盖当前视图
      try {
        var d = JSON.parse(ev.data);
        var sys = d.system || {};
        var ps = d.policy || {};
        setGauge(sys.mem_pct, levelOf(sys.mem_pct));
        $("mCpu").textContent = (sys.cpu_pct || 0).toFixed(0) + "%";
        $("barCpu").style.width = Math.min(100, sys.cpu_pct || 0) + "%";
        $("mNet").textContent = fmtRate(sys.net_recv_bps || 0);
        $("mCommit").textContent = (sys.commit_pct || 0).toFixed(0) + "%";
        $("barCommit").style.width = Math.min(100, sys.commit_pct || 0) + "%";
        $("mHandles").textContent = (sys.handle_count || 0) + " / " + (sys.net_conns || 0);
        $("barHandles").style.width = Math.min(100, (sys.handle_count || 0) / 60000 * 100) + "%";
        if (ps.reason) {
          var mps = $("modalPolicyState");
          if (mps) mps.textContent = "当前策略：" + ps.reason;
        }
        if (d.processes && d.processes.length) renderProcesses(d.processes);
      } catch (e) { /* 忽略 */ }
    };
    es.onerror = function () {
      state.connected = false;
      // 会话被其他端锁定或服务重启后锁定：探测锁定状态并切到锁屏
      if (state.locked) return;
      fetch(API + "/api/lock", { credentials: "same-origin" })
        .then(function (r) { return r.json(); })
        .then(function (j) { if (j && j.locked) enterLocked(); })
        .catch(function () { /* ignore */ });
    };
  }

  function levelOf(pct) {
    var st = state.settings || {};
    var deep = st.deep_threshold_pct || 95, pred = st.predict_threshold_pct || 88, emg = st.emergency_threshold_pct || 98;
    if (pct >= emg) return "danger";
    if (pct >= deep) return "warn";
    if (pct >= pred) return "watch";
    return "good";
  }

  // ---------------- 启动 ----------------
  function startApp() {
    initChart();
    bindUI();
    loadHosts();
    loadSettings().then(loadOverview).then(loadSeries);
    connectStream();
    state.timers.push(setInterval(function () { if (!state.locked) loadOverview(); }, 5000));
    state.timers.push(setInterval(function () { if (!state.locked) loadSeries(); }, 15000));
    state.timers.push(setInterval(function () { if (!state.locked) loadHosts(); }, 30000));
    state.timers.push(setInterval(function () { if (!state.locked) loadSideData(); }, 10000));
    loadSideData();

    // 渲染自检：?probe=1 把行对齐与卡片内部溢出情况写进 DOM，便于 headless 校验
    if (/[?&]probe=1/.test(window.location.search)) {
      setTimeout(function () {
        function info(el) {
          var r = el.getBoundingClientRect();
          return {
            cls: el.className,
            top: Math.round(r.top * 10) / 10,
            bottom: Math.round(r.bottom * 10) / 10,
            left: Math.round(r.left * 10) / 10,
            right: Math.round(r.right * 10) / 10,
            h: Math.round(r.height * 10) / 10,
            scrollOver: Math.max(el.scrollHeight - el.clientHeight, el.scrollWidth - el.clientWidth)
          };
        }
        var layout = document.querySelector(".layout");
        var items = layout ? Array.prototype.slice.call(layout.children) : [];
        var rowPairs = [[0, 1], [2, 3], [4, 5]];
        var pairs = rowPairs.map(function (p) {
          if (!items[p[0]] || !items[p[1]]) return null;
          var a = items[p[0]].getBoundingClientRect(), b = items[p[1]].getBoundingClientRect();
          return { topDiff: Math.round(Math.abs(a.top - b.top) * 100) / 100, bottomDiff: Math.round(Math.abs(a.bottom - b.bottom) * 100) / 100 };
        });
        var cardOverflow = [];
        document.querySelectorAll(".layout .card").forEach(function (c) {
          var cr = c.getBoundingClientRect();
          var last = c.lastElementChild;
          var over = last ? Math.round((last.getBoundingClientRect().bottom - cr.bottom + 1) * 10) / 10 : 0;
          if (over > 0) cardOverflow.push(c.className + ":" + over);
        });
        var res = {
          vp: window.innerWidth + "x" + window.innerHeight,
          layoutScrollY: layout ? layout.scrollHeight - layout.clientHeight : -1,
          layoutBottomVsViewport: layout ? Math.round((layout.getBoundingClientRect().bottom - window.innerHeight) * 10) / 10 : 0,
          rowPairs: pairs,
          cardLastChildOverflow: cardOverflow,
          cards: items.map(info)
        };
        var pre = document.createElement("pre");
        pre.id = "probeJson";
        pre.style.display = "none";
        pre.textContent = JSON.stringify(res);
        document.body.appendChild(pre);
        document.title = "probe maxTopDiff=" + Math.max.apply(null, pairs.map(function (p) { return p.topDiff; })) +
          " maxBottomDiff=" + Math.max.apply(null, pairs.map(function (p) { return p.bottomDiff; })) +
          " cardOverflow=" + cardOverflow.length;
      }, 1800);
    }
    // ?settings=1 直接打开设置浮窗（截图/排障用）
    if (/[?&]settings=1/.test(window.location.search)) {
      setTimeout(openModal, 400);
    }
    // ?info=ports 直接切到「监听端口」标签
    if (/[?&]info=ports/.test(window.location.search)) {
      setTimeout(function () { switchInfoTab("pane-ports"); }, 500);
    }

    window.addEventListener("pywebviewready", function () {
      state.pyReady = true;
    });
    if (window.pywebview && window.pywebview.api) state.pyReady = true;

    // 共享给 views.js（实时监控 / 回溯 / 应用时长 / 系统诊断）
    window.VigilCore = {
      state: state, api: api, qs: qs, toast: toast, escapeHtml: escapeHtml,
      fmtBytes: fmtBytes, fmtRate: fmtRate, fmtMin: fmtMin, fmtUptime: fmtUptime,
      fmtTime: fmtTime, fmtDateTime: fmtDateTime, fmtDur: fmtDur, fmtClock: fmtTime,
      todayStr: todayStr, hexA: hexA, levelOf: levelOf, switchView: switchView,
      isLight: isLight, chartTheme: chartTheme, setTheme: setTheme,
      fmtCount: function (n) { n = Number(n) || 0; return n >= 10000 ? (n / 10000).toFixed(1) + " 万" : String(Math.round(n)); }
    };
    if (window.VigilViews && window.VigilViews.init) window.VigilViews.init();
    var h = (location.hash || "").replace("#", "");
    if (VIEWS.indexOf(h) >= 0) switchView(h);
  }

  function boot() {
    // 先同步主题 UI，再探测是否处于锁定状态：锁定时不加载任何监控数据
    syncThemeUI();
    fetch(API + "/api/lock", { credentials: "same-origin" })
      .then(function (r) { return r.json(); })
      .then(function (j) {
        if (j && j.locked) { enterLocked(); return; }
        startApp();
      })
      .catch(function () { startApp(); });
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot);
  else boot();
})();
