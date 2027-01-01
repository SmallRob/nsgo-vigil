/* ============================================================
   Vigil 多视图页逻辑：实时监控 / 趋势回溯 / 应用时长 / 系统诊断
   依赖 app.js 暴露的 window.VigilCore（C）
   ============================================================ */
(function () {
  "use strict";

  var C = null;
  function core() { if (!C) C = window.VigilCore; return C; }
  function $(id) { return document.getElementById(id); }
  function h(s) { return core().escapeHtml(s); }

  var R = {
    view: "overview",
    rt: { chart: null, timer: null, paused: false, sort: "cpu", filter: "", data: null, lastRender: 0 },
    replay: { chart: null, day: "", metric: "cpu", sortPeak: false, onlySnap: false, data: null, snaps: [], byMin: {}, selectedMinute: 0, loading: false },
    apps: { range: "7d", hourChart: null, trendChart: null, loading: false },
    diag: { days: 7, filter: "all", data: null, expanded: "", loading: false },
    drawer: { sort: "cpu", snap: null, nearList: null, nearTitle: "" },
    charts: {}
  };

  function hostParam() {
    var hid = core().state.hostId;
    return hid ? "&host_id=" + encodeURIComponent(hid) : "";
  }

  function chartOf(key, elId) {
    if (!R.charts[key]) {
      var el = $(elId);
      if (!el || !window.echarts) return null;
      R.charts[key] = echarts.init(el, null, { renderer: "canvas" });
    }
    return R.charts[key];
  }

  function resizeCharts() {
    Object.keys(R.charts).forEach(function (k) {
      try { R.charts[k].resize(); } catch (e) { /* ignore */ }
    });
  }

  function ct() {
    return core().chartTheme ? core().chartTheme() : {
      axisText: "#607296", axisLine: "rgba(120,160,220,.18)", split: "rgba(120,160,220,.08)",
      legend: "#8fa3c4", pointer: "rgba(120,190,255,.45)",
      tooltipBg: "rgba(18,27,45,.96)", tooltipBorder: "rgba(120,160,220,.25)", tooltipText: "#e8eefb"
    };
  }
  function axisText() { return { color: ct().axisText, fontSize: 10.5 }; }
  function tooltipStyle() {
    var t = ct();
    return {
      backgroundColor: t.tooltipBg, borderColor: t.tooltipBorder,
      textStyle: { color: t.tooltipText, fontSize: 12 }
    };
  }

  // ============================================================
  // 实时监控
  // ============================================================
  var SORT_LABEL = { cpu: "CPU", mem: "内存", io_read: "磁盘读取", io_write: "磁盘写入", io: "综合 IO" };

  function initRealtime() {
    var seg = $("rtSortSeg");
    if (seg) seg.addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      Array.prototype.forEach.call(this.children, function (c) { c.classList.remove("on"); });
      b.classList.add("on");
      R.rt.sort = b.dataset.sort;
      if (R.rt.data) renderRtProcs(R.rt.data.processes || []);
    });
    var f = $("rtFilter");
    if (f) f.addEventListener("input", function () {
      R.rt.filter = this.value.trim().toLowerCase();
      if (R.rt.data) renderRtProcs(R.rt.data.processes || []);
    });
    var pause = $("rtPause");
    if (pause) pause.addEventListener("click", function () {
      R.rt.paused = !R.rt.paused;
      pause.textContent = R.rt.paused ? "继续" : "暂停";
      var tag = $("rtLiveTag");
      tag.classList.toggle("paused", R.rt.paused);
      tag.innerHTML = R.rt.paused ? "<i></i>已暂停" : "<i></i>实时";
      if (!R.rt.paused) loadRealtime();
    });
    R.rt.timer = setInterval(function () {
      if (core().state && core().state.locked) return;
      if (R.view === "realtime" && !R.rt.paused) loadRealtime();
    }, 2000);
  }

  function loadRealtime() {
    var c = core();
    return c.api("/api/realtime?seconds=60" + hostParam())
      .then(function (d) { R.rt.data = d; renderRealtime(d); })
      .catch(function (e) {
        var sub = $("rtSub");
        if (sub) sub.textContent = "实时数据加载失败：" + e.message;
      });
  }

  function renderRealtime(d) {
    var c = core();
    var pts = d.points || [];
    var sys = d.system || {};
    var chart = chartOf("rt", "rtChart");
    if (chart) {
      var x = [], cpu = [], mem = [];
      pts.forEach(function (p) {
        x.push(p.ts * 1000);
        cpu.push(Number(p.cpu_pct || 0));
        mem.push(Number(p.mem_pct || 0));
      });
      chart.setOption({
        backgroundColor: "transparent",
        animationDuration: 260,
        grid: { left: 42, right: 16, top: 28, bottom: 22 },
        legend: {
          top: 2, right: 6, itemWidth: 12, itemHeight: 7,
          textStyle: { color: ct().legend, fontSize: 11 }, data: ["CPU", "内存"]
        },
        tooltip: Object.assign({
          trigger: "axis",
          axisPointer: { type: "line", lineStyle: { color: ct().pointer } },
          formatter: function (ps) {
            var t = new Date(ps[0].value[0]).toLocaleTimeString("zh-CN", { hour12: false });
            return t + ps.map(function (p) {
              return "<br/>" + p.marker + p.seriesName + " " + Number(p.value[1]).toFixed(1) + "%";
            }).join("");
          }
        }, tooltipStyle()),
        xAxis: {
          type: "time", boundaryGap: false,
          axisLine: { lineStyle: { color: ct().axisLine } },
          axisLabel: Object.assign({ hideOverlap: true }, axisText()),
          splitLine: { show: false }
        },
        yAxis: {
          type: "value", min: 0, max: 100,
          axisLine: { show: false }, axisTick: { show: false },
          axisLabel: Object.assign({ formatter: "{value}%" }, axisText()),
          splitLine: { lineStyle: { color: ct().split } }
        },
        series: [
          {
            name: "CPU", type: "line", smooth: 0.25, showSymbol: false, data: x.map(function (t, i) { return [t, cpu[i]]; }),
            lineStyle: { width: 2, color: "#4d8bff", shadowColor: "rgba(77,139,255,.45)", shadowBlur: 8 },
            itemStyle: { color: "#4d8bff" },
            areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: "rgba(77,139,255,.26)" }, { offset: 1, color: "rgba(77,139,255,0)" }]) }
          },
          {
            name: "内存", type: "line", smooth: 0.25, showSymbol: false, data: x.map(function (t, i) { return [t, mem[i]]; }),
            lineStyle: { width: 2, color: "#3ddc97", shadowColor: "rgba(61,220,151,.45)", shadowBlur: 8 },
            itemStyle: { color: "#3ddc97" },
            areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: "rgba(61,220,151,.22)" }, { offset: 1, color: "rgba(61,220,151,0)" }]) }
          }
        ]
      });
    }
    var sub = $("rtSub");
    if (sub) sub.textContent = "CPU / 内存实时曲线 · 共 " + pts.length + " 个采样点 · 每 2 秒刷新";

    // 多核负载
    var cores = sys.cpu_cores && sys.cpu_cores.length ? sys.cpu_cores
      : (pts.length ? (pts[pts.length - 1].cpu_cores || []) : []);
    var coreBox = $("rtCores");
    if (coreBox) {
      if (!cores.length) {
        coreBox.innerHTML = '<div class="empty-state">当前主机未提供多核数据</div>';
      } else {
        coreBox.innerHTML = cores.map(function (v, i) {
          var val = Math.max(0, Math.min(100, Number(v) || 0));
          var cls = val >= 85 ? "hot" : (val >= 60 ? "warm" : "");
          return '<div class="core-item"><div class="core-head"><span>核心 ' + (i + 1) + '</span><b>' +
            val.toFixed(0) + '%</b></div><div class="core-bar ' + cls + '"><i style="width:' + val + '%"></i></div></div>';
        }).join("");
      }
    }
    var meta = $("rtCoreMeta");
    if (meta) meta.textContent = (cores.length || 0) + " 逻辑核 · 实时";
    var foot = $("rtMeta");
    if (foot) {
      var freq = Number(sys.cpu_freq || 0);
      var freqTxt = freq > 0 ? (freq >= 1000 ? (freq / 1000).toFixed(2) + " GHz" : freq.toFixed(0) + " MHz") : "—";
      var tempTxt = (sys.temp_cpu === null || sys.temp_cpu === undefined) ? "不可用" : (Number(sys.temp_cpu).toFixed(1) + " °C");
      foot.innerHTML = '<span>频率 <b>' + freqTxt + '</b></span><span>温度 <b>' + tempTxt +
        '</b></span><span>进程 <b>' + (sys.procs_total || 0) + '</b></span><span>运行 <b>' + c.fmtUptime(sys.uptime_sec || 0) + '</b></span>';
    }
    renderRtProcs(d.processes || []);
  }

  function renderRtProcs(list) {
    var c = core();
    var box = $("rtProcs");
    if (!box) return;
    var sort = R.rt.sort;
    var key = {
      cpu: function (p) { return p.cpu_pct || 0; },
      mem: function (p) { return p.mem_rss || 0; },
      io_read: function (p) { return p.io_read_bps || 0; },
      io_write: function (p) { return p.io_write_bps || 0; },
      io: function (p) { return (p.io_read_bps || 0) + (p.io_write_bps || 0); }
    }[sort] || function (p) { return p.cpu_pct || 0; };
    var filter = R.rt.filter;
    var rows = list.filter(function (p) {
      if (!filter) return true;
      return (String(p.name || "").toLowerCase().indexOf(filter) >= 0) ||
        String(p.pid).indexOf(filter) >= 0;
    });
    rows.sort(function (a, b) { return key(b) - key(a); });
    var sub = $("rtProcSub");
    if (sub) sub.textContent = "按 " + (SORT_LABEL[sort] || "CPU") + " 排序 · 每 2 秒刷新 · 共 " + list.length + " 个进程";
    if (!rows.length) { box.innerHTML = '<div class="empty-state">没有匹配的进程</div>'; return; }
    box.innerHTML = rows.slice(0, 40).map(function (p, i) {
      var cpu = Number(p.cpu_pct || 0);
      var rk = "r" + Math.min(i + 1, 5);
      return '<div class="rt-row">' +
        '<span class="proc-rank ' + rk + '">' + (i + 1) + '</span>' +
        '<span class="nm" title="' + h(p.name) + '">' + h(p.name) +
        (p.parent_name ? '<small>' + h(p.parent_name) + '</small>' : '') + '</span>' +
        '<span class="num cool">' + (p.pid || 0) + '</span>' +
        '<span class="num cpu' + (cpu >= 50 ? ' hot' : '') + '">' + cpu.toFixed(1) + '%</span>' +
        '<span class="num mem">' + c.fmtBytes(p.mem_rss || 0) + '</span>' +
        '<span class="num rd">' + c.fmtRate(p.io_read_bps || 0) + '</span>' +
        '<span class="num wr">' + c.fmtRate(p.io_write_bps || 0) + '</span>' +
        '<span class="num cool">' + (p.threads || 0) + '</span>' +
        '</div>';
    }).join("");
  }

  // ============================================================
  // 趋势回溯
  // ============================================================
  var MIN_LIMIT = 420;

  function initReplay() {
    var dayInput = $("rpDay");
    if (dayInput) {
      dayInput.value = core().todayStr();
      dayInput.addEventListener("change", function () { R.replay.day = this.value; loadReplay(); });
    }
    var seg = $("rpMetricSeg");
    if (seg) seg.addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      Array.prototype.forEach.call(this.children, function (c) { c.classList.remove("on"); });
      b.classList.add("on");
      R.replay.metric = b.dataset.metric;
      if (R.replay.data) renderReplay(R.replay.data);
    });
    var sortBtn = $("rpSortBtn");
    if (sortBtn) sortBtn.addEventListener("click", function () {
      R.replay.sortPeak = !R.replay.sortPeak;
      this.textContent = R.replay.sortPeak ? "峰值优先" : "按时间";
      this.classList.toggle("btn-primary", R.replay.sortPeak);
      if (R.replay.data) renderReplay(R.replay.data);
    });
    var only = $("rpOnlySnap");
    if (only) only.addEventListener("change", function () {
      R.replay.onlySnap = this.checked;
      if (R.replay.data) renderReplay(R.replay.data);
    });
    var refresh = $("rpRefresh");
    if (refresh) refresh.addEventListener("click", loadReplay);

    var chart = chartOf("rp", "rpChart");
    if (chart) {
      chart.on("click", function (params) {
        if (params && params.dataIndex >= 0 && params.data && params.data.ts) {
          selectMinute(params.data.ts);
        }
      });
    }
  }

  function loadReplay() {
    var c = core();
    var day = R.replay.day || ($("rpDay") ? $("rpDay").value : "") || c.todayStr();
    R.replay.day = day;
    var meta = $("rpMeta");
    if (meta) meta.textContent = "加载中…";
    Promise.all([
      c.api("/api/peak-minutes?day=" + encodeURIComponent(day) + hostParam()),
      c.api("/api/snapshots?day=" + encodeURIComponent(day) + "&limit=300" + hostParam())
    ]).then(function (res) {
      var data = res[0];
      var snaps = (res[1] && res[1].snapshots) || [];
      data.snapshots = snaps;
      R.replay.data = data;
      R.replay.snaps = snaps;
      R.replay.byMin = {};
      snaps.forEach(function (s) {
        var m = Math.floor(s.ts / 60) * 60;
        (R.replay.byMin[m] = R.replay.byMin[m] || []).push(s);
      });
      R.replay.selectedMinute = 0;
      renderReplay(data);
      // 自动选中峰值分钟，右侧展示该分钟快照
      var peaks = (data.peaks && data.peaks[R.replay.metric]) || [];
      if (peaks.length) {
        var m0 = peaks[0].ts;
        if (R.replay.byMin[m0]) selectMinute(m0);
        else renderDefaultSnaps();
      } else renderDefaultSnaps();
    }).catch(function (e) {
      if (meta) meta.textContent = "加载失败：" + e.message;
    });
  }

  function renderReplay(data) {
    var c = core();
    var metric = R.replay.metric;
    var isCpu = metric === "cpu";
    var field = isCpu ? "cpu" : "mem";
    var minutes = data.minutes || [];
    var snaps = data.snapshots || [];

    var meta = $("rpMeta");
    if (meta) meta.textContent = data.day + " · " + minutes.length + " 个采样分钟 · 快照 " + snaps.length + " 条";

    // 曲线
    var chart = chartOf("rp", "rpChart");
    if (chart) {
      var x = [], avg = [], max = [];
      minutes.forEach(function (m) {
        x.push(new Date(m.ts * 1000).toLocaleTimeString("zh-CN", { hour12: false, hour: "2-digit", minute: "2-digit" }));
        avg.push([m.ts * 1000, m[field + "_avg"]]);
        max.push([m.ts * 1000, m[field + "_max"]]);
      });
      var color = isCpu ? "#4d8bff" : "#3ddc97";
      chart.setOption({
        backgroundColor: "transparent",
        animationDuration: 300,
        grid: { left: 42, right: 16, top: 28, bottom: 24 },
        legend: { top: 2, right: 6, itemWidth: 12, itemHeight: 7, textStyle: { color: ct().legend, fontSize: 11 }, data: ["均值", "峰值"] },
        tooltip: Object.assign({
          trigger: "axis",
          formatter: function (ps) {
            var t = new Date(ps[0].value[0]).toLocaleTimeString("zh-CN", { hour12: false, hour: "2-digit", minute: "2-digit" });
            return t + ps.map(function (p) {
              return "<br/>" + p.marker + p.seriesName + " " + Number(p.value[1]).toFixed(1) + "%";
            }).join("");
          }
        }, tooltipStyle()),
        xAxis: {
          type: "time", boundaryGap: false,
          axisLine: { lineStyle: { color: ct().axisLine } },
          axisLabel: Object.assign({ hideOverlap: true, formatter: function (v) { return new Date(v).toLocaleTimeString("zh-CN", { hour12: false, hour: "2-digit", minute: "2-digit" }); } }, axisText()),
          splitLine: { show: false }
        },
        yAxis: {
          type: "value", min: 0, max: 100,
          axisLine: { show: false }, axisTick: { show: false },
          axisLabel: Object.assign({ formatter: "{value}%" }, axisText()),
          splitLine: { lineStyle: { color: ct().split } }
        },
        series: [
          {
            name: "均值", type: "line", smooth: 0.25, showSymbol: false, data: avg,
            lineStyle: { width: 2, color: color }, itemStyle: { color: color },
            areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: c.hexA(color, 0.24) }, { offset: 1, color: c.hexA(color, 0) }]) }
          },
          {
            name: "峰值", type: "line", smooth: 0.2, showSymbol: false, data: max,
            lineStyle: { width: 1.5, type: "dashed", color: "#ffa23a" }, itemStyle: { color: "#ffa23a" }
          }
        ]
      });
      // 点击回调需要拿到 ts：用 data 数组映射
      chart.off("click");
      chart.on("click", function (params) {
        var arr = params.seriesIndex === 0 ? avg : max;
        if (params.dataIndex >= 0 && arr[params.dataIndex]) {
          selectMinute(Math.floor(arr[params.dataIndex][0] / 1000 / 60) * 60);
        }
      });
    }

    // 峰值分钟
    var peaks = ((data.peaks && data.peaks[field]) || []).slice(0, 8);
    var pbox = $("rpPeaks");
    if (pbox) {
      if (!peaks.length) pbox.innerHTML = '<div class="empty-state">该日暂无采样数据</div>';
      else {
        var maxV = Math.max.apply(null, peaks.map(function (p) { return p[field + "_max"]; })) || 1;
        pbox.innerHTML = peaks.map(function (p) {
          var t = new Date(p.ts * 1000).toLocaleTimeString("zh-CN", { hour12: false, hour: "2-digit", minute: "2-digit" });
          var hasSnap = (R.replay.byMin[p.ts] || []).length > 0;
          return '<div class="peak-row" data-ts="' + p.ts + '">' +
            '<span class="pt">' + t + '</span>' +
            '<span class="pbar"><i style="width:' + Math.max(6, p[field + "_max"] / maxV * 100) + '%"></i></span>' +
            '<span class="pv">' + p[field + "_max"].toFixed(0) + '%' + (hasSnap ? '<i class="snap-dot" title="有回溯快照"></i>' : '') + '</span>' +
            '</div>';
        }).join("");
      }
      bindMinuteClicks(pbox);
    }
    var psub = $("rpPeakSub");
    if (psub) psub.textContent = (isCpu ? "CPU" : "内存") + " 峰值 Top " + peaks.length;

    // 分钟明细
    var list = minutes.filter(function (m) { return R.replay.onlySnap ? (R.replay.byMin[m.ts] || []).length > 0 : true; });
    list = list.slice();
    if (R.replay.sortPeak) list.sort(function (a, b) { return b[field + "_max"] - a[field + "_max"]; });
    var shown = list.slice(0, MIN_LIMIT);
    var mbox = $("rpMinutes");
    var msub = $("rpMinSub");
    if (msub) msub.textContent = list.length + " 分钟" + (list.length > MIN_LIMIT ? "（显示前 " + MIN_LIMIT + " 条）" : "");
    if (mbox) {
      if (!shown.length) mbox.innerHTML = '<div class="empty-state">没有符合条件的分钟</div>';
      else {
        mbox.innerHTML = shown.map(function (m) {
          var t = new Date(m.ts * 1000).toLocaleTimeString("zh-CN", { hour12: false, hour: "2-digit", minute: "2-digit" });
          var snapN = (R.replay.byMin[m.ts] || []).length;
          var on = m.ts === R.replay.selectedMinute ? " on" : "";
          return '<div class="rp-min-row' + on + '" data-ts="' + m.ts + '">' +
            '<span class="t">' + t + '</span>' +
            '<span class="n' + (isCpu ? ' peak' : '') + '">' + m.cpu_avg.toFixed(1) + '%</span>' +
            '<span class="n peak">' + m.cpu_max.toFixed(1) + '%</span>' +
            '<span class="n">' + m.mem_avg.toFixed(1) + '%</span>' +
            '<span class="n peak">' + m.mem_max.toFixed(1) + '%</span>' +
            '<span class="snap-n' + (snapN ? ' has' : '') + '">' + (snapN ? snapN + ' 条' : '—') + '</span>' +
            '</div>';
        }).join("");
        bindMinuteClicks(mbox);
      }
    }
    if (R.replay.selectedMinute) renderMinuteSnaps(R.replay.selectedMinute);
  }

  function bindMinuteClicks(box) {
    if (box._bound) return;
    box._bound = true;
    box.addEventListener("click", function (e) {
      var row = e.target.closest("[data-ts]");
      if (row) selectMinute(Number(row.dataset.ts));
    });
  }

  function selectMinute(ts) {
    R.replay.selectedMinute = ts;
    Array.prototype.forEach.call(document.querySelectorAll("#rpMinutes .rp-min-row"), function (r) {
      r.classList.toggle("on", Number(r.dataset.ts) === ts);
    });
    renderMinuteSnaps(ts);
  }

  function snapRowHtml(s) {
    var t = new Date(s.ts * 1000).toLocaleTimeString("zh-CN", { hour12: false });
    var trig = s.trigger === "high" ? '<span class="badge high">高负载</span>' : '<span class="badge periodic">周期</span>';
    return '<div class="snap-row" data-id="' + s.id + '">' +
      '<span class="st">' + t + '</span>' +
      '<span class="sd">' + trig + ' ' + h(s.top_proc || "—") + ' · ' + (s.proc_count || 0) + ' 个进程</span>' +
      '<span class="sv">CPU <b>' + Number(s.cpu_pct || 0).toFixed(0) + '%</b> · 内存 ' + Number(s.mem_pct || 0).toFixed(0) + '%</span>' +
      '</div>';
  }

  function bindSnapClicks(box) {
    box.onclick = function (e) {
      var row = e.target.closest("[data-id]");
      if (row) openSnapshot(Number(row.dataset.id));
    };
  }

  function renderMinuteSnaps(ts) {
    var box = $("rpSnaps");
    var sub = $("rpSnapSub");
    if (!box) return;
    var list = R.replay.byMin[ts] || [];
    var t = new Date(ts * 1000).toLocaleTimeString("zh-CN", { hour12: false, hour: "2-digit", minute: "2-digit" });
    if (!list.length) {
      if (sub) sub.textContent = t + " 这一分钟没有回溯快照";
      box.innerHTML = '<div class="empty-state">该分钟没有回溯快照<br/>后台每 5 分钟或高负载时自动记录</div>';
      return;
    }
    if (sub) sub.textContent = t + " · 共 " + list.length + " 条快照，点击查看当时进程明细";
    box.innerHTML = list.map(snapRowHtml).join("");
    bindSnapClicks(box);
  }

  function renderDefaultSnaps() {
    var box = $("rpSnaps");
    var sub = $("rpSnapSub");
    if (!box) return;
    var snaps = (R.replay.snaps || []).slice(0, 12);
    if (!snaps.length) {
      if (sub) sub.textContent = "该日暂无回溯快照";
      box.innerHTML = '<div class="empty-state">该日暂无回溯快照<br/>后台每 5 分钟或高负载时自动记录</div>';
      return;
    }
    if (sub) sub.textContent = "最近 " + snaps.length + " 条快照，点击查看当时进程明细";
    box.innerHTML = snaps.map(snapRowHtml).join("");
    bindSnapClicks(box);
  }

  // ============================================================
  // 抽屉（回溯快照详情 / 事件附近快照）
  // ============================================================
  function showDrawer(title, sub) {
    $("drawerTitle").textContent = title;
    $("drawerSub").textContent = sub || "";
    $("drawer").hidden = false;
    $("drawerBackdrop").hidden = false;
  }
  function hideDrawer() {
    $("drawer").hidden = true;
    $("drawerBackdrop").hidden = true;
    R.drawer.snap = null;
    R.drawer.nearList = null;
  }

  function openSnapshot(id) {
    var c = core();
    showDrawer("回溯快照", "加载中…");
    $("drawerBody").innerHTML = '<div class="empty-state">正在读取快照…</div>';
    c.api("/api/snapshots/" + id).then(function (s) {
      R.drawer.snap = s;
      R.drawer.nearList = null;
      renderSnapshotDrawer(s);
    }).catch(function (e) {
      $("drawerSub").textContent = "读取失败：" + e.message;
    });
  }

  function renderSnapshotDrawer(s) {
    var c = core();
    var sys = s.system || {};
    var procs = s.processes || [];
    showDrawer("回溯快照", c.fmtDateTime(s.ts) + " · " + (s.trigger === "high" ? "高负载触发" : "周期记录"));
    var sort = R.drawer.sort;
    var key = {
      cpu: function (p) { return p.cpu_pct || 0; },
      mem: function (p) { return p.mem_rss || 0; },
      io_read: function (p) { return p.io_read_bps || 0; },
      io_write: function (p) { return p.io_write_bps || 0; }
    }[sort] || function (p) { return p.cpu_pct || 0; };
    var sorted = procs.slice().sort(function (a, b) { return key(b) - key(a); }).slice(0, 30);
    var tempTxt = (sys.temp_cpu === null || sys.temp_cpu === undefined) ? "—" : (Number(sys.temp_cpu).toFixed(1) + "°C");
    var html = '' +
      '<div class="drawer-kpis">' +
      '<div class="drawer-kpi"><span>CPU</span><b>' + Number(s.cpu_pct || 0).toFixed(1) + '%</b></div>' +
      '<div class="drawer-kpi"><span>内存</span><b>' + Number(s.mem_pct || 0).toFixed(1) + '%</b></div>' +
      '<div class="drawer-kpi"><span>磁盘读 / 写</span><b style="font-size:11.5px">' + c.fmtRate(s.disk_read_bps || 0) + ' / ' + c.fmtRate(s.disk_write_bps || 0) + '</b></div>' +
      '<div class="drawer-kpi"><span>网络 收 / 发</span><b style="font-size:11.5px">' + c.fmtRate(s.net_recv_bps || 0) + ' / ' + c.fmtRate(s.net_sent_bps || 0) + '</b></div>' +
      '</div>' +
      '<div class="drawer-note">触发方式：' + (s.trigger === "high" ? '<span class="badge high">高负载触发</span>' : '<span class="badge periodic">周期记录</span>') +
      ' · 进程 ' + procs.length + ' 个 · 温度 ' + tempTxt + ' · 进程数 ' + (sys.procs_total || '—') + '</div>' +
      '<div class="drawer-sec-title"><span>当时进程排行</span>' +
      '<span class="seg" id="dwSortSeg">' +
      '<button data-sort="cpu"' + (sort === "cpu" ? ' class="on"' : '') + '>CPU</button>' +
      '<button data-sort="mem"' + (sort === "mem" ? ' class="on"' : '') + '>内存</button>' +
      '<button data-sort="io_read"' + (sort === "io_read" ? ' class="on"' : '') + '>读取</button>' +
      '<button data-sort="io_write"' + (sort === "io_write" ? ' class="on"' : '') + '>写入</button>' +
      '</span></div>' +
      '<div class="data-head dw-cols"><span>#</span><span>进程</span><span>CPU</span><span>内存</span><span>读取</span><span>写入</span></div>' +
      '<div class="data-list" style="flex:0 0 auto;overflow:visible">' +
      (sorted.length ? sorted.map(function (p, i) {
        return '<div class="dw-row">' +
          '<span class="proc-rank r' + Math.min(i + 1, 5) + '">' + (i + 1) + '</span>' +
          '<span class="nm" title="' + h(p.name) + '">' + h(p.name) + ' <small style="color:var(--txt-mute);font-size:10px">' + (p.pid || '') + '</small></span>' +
          '<span class="num" style="color:var(--blue)">' + Number(p.cpu_pct || 0).toFixed(1) + '%</span>' +
          '<span class="num" style="color:var(--mint)">' + c.fmtBytes(p.mem_rss || 0) + '</span>' +
          '<span class="num" style="color:var(--cyan)">' + c.fmtRate(p.io_read_bps || 0) + '</span>' +
          '<span class="num" style="color:var(--purple)">' + c.fmtRate(p.io_write_bps || 0) + '</span>' +
          '</div>';
      }).join("") : '<div class="empty-state">快照中没有进程数据</div>') +
      '</div>';
    var body = $("drawerBody");
    body.innerHTML = html;
    var seg = $("dwSortSeg");
    if (seg) seg.addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      R.drawer.sort = b.dataset.sort;
      renderSnapshotDrawer(R.drawer.snap);
    });
  }

  function openNearby(ts, list, title) {
    var c = core();
    R.drawer.nearList = list;
    R.drawer.nearTitle = title || "";
    showDrawer("事件附近快照", c.fmtDateTime(ts) + " 前后 8 分钟 · " + list.length + " 条");
    if (!list.length) {
      $("drawerBody").innerHTML = '<div class="empty-state">该时刻附近没有回溯快照<br/>后台每 5 分钟或高负载时自动记录</div>';
      return;
    }
    $("drawerBody").innerHTML = '<div class="drawer-note">' + h(R.drawer.nearTitle) + '</div>' +
      '<div class="drawer-snap-list">' + list.map(snapRowHtml).join("") + '</div>';
    bindSnapClicks($("drawerBody"));
  }

  // ============================================================
  // 应用时长
  // ============================================================
  function rangeBounds(range) {
    var c = core();
    var today = c.todayStr();
    if (range === "day") return { start: today, end: today, days: 1 };
    if (range === "7d") return { start: c.todayStr(-6), end: today, days: 7 };
    if (range === "30d") return { start: c.todayStr(-29), end: today, days: 30 };
    var d = new Date();
    if (range === "month") {
      var first = d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-01";
      var dayNo = d.getDate();
      return { start: first, end: today, days: dayNo };
    }
    var y0 = d.getFullYear() + "-01-01";
    var doy = Math.floor((d - new Date(d.getFullYear(), 0, 1)) / 86400000) + 1;
    return { start: y0, end: today, days: doy };
  }

  function initApps() {
    var seg = $("apRangeSeg");
    if (seg) seg.addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      Array.prototype.forEach.call(this.children, function (c) { c.classList.remove("on"); });
      b.classList.add("on");
      R.apps.range = b.dataset.range;
      loadApps();
    });
  }

  function loadApps() {
    var c = core();
    var range = R.apps.range;
    var b = rangeBounds(range);
    var exportDays = { day: 1, "7d": 7, "30d": 30 }[range] || b.days;
    var exp = $("apExport");
    if (exp) exp.href = "/api/apps/export.csv?days=" + exportDays + hostParam();
    var meta = $("apRangeMeta");
    if (meta) meta.textContent = b.start + " ~ " + b.end;
    if (R.apps.loading) return;
    R.apps.loading = true;
    Promise.all([
      c.api("/api/apps/range?start=" + b.start + "&end=" + b.end + hostParam()),
      c.api("/api/apps/hourly?day=" + c.todayStr() + hostParam()),
      c.api("/api/apps/calendar?days=371" + hostParam())
    ]).then(function (res) {
      R.apps.loading = false;
      renderApps(res[0], res[1], res[2], b);
    }).catch(function (e) {
      R.apps.loading = false;
      if (meta) meta.textContent = "加载失败：" + e.message;
    });
  }

  function renderApps(data, hourly, calendar, bounds) {
    var c = core();
    var apps = data.apps || [];
    var total = Number(data.total_seconds || 0);
    var activeDays = (data.days || []).filter(function (d) { return (d.seconds || 0) > 0; }).length;

    $("apTotal").textContent = total > 0 ? c.fmtDur(total) : "暂无记录";
    $("apTotalSub").textContent = (data.start || "") + " ~ " + (data.end || "");
    $("apCount").textContent = apps.length + " 个";
    $("apCountSub").textContent = "活跃 " + activeDays + " 天";
    $("apAvg").textContent = activeDays ? c.fmtDur(total / activeDays) : "--";
    $("apAvgSub").textContent = "按活跃日折算";
    var cur = data.current || {};
    $("apCurrent").textContent = cur.app || "未检测到前台窗口";
    $("apCurrentSub").textContent = cur.title ? cur.title.slice(0, 56) : (cur.app ? "交互式会话前台应用" : "非交互式/无前台窗口");
    $("apRankMeta").textContent = "共 " + apps.length + " 个应用";
    $("apHourSub").textContent = (hourly.day || c.todayStr()) + " · 24 小时分布（共 " + c.fmtDur(hourly.total_seconds || 0) + "）";

    // 排行
    var rankBox = $("apRankList");
    var top = apps.slice(0, 18);
    if (!top.length) rankBox.innerHTML = '<div class="empty-state">该区间暂无应用使用记录</div>';
    else {
      var maxSec = Number(top[0].seconds || 1) || 1;
      rankBox.innerHTML = top.map(function (a, i) {
        var sec = Number(a.seconds || 0);
        var pct = total > 0 ? (sec / total * 100) : 0;
        return '<div class="rank-row">' +
          '<span class="proc-rank r' + Math.min(i + 1, 5) + '">' + (i + 1) + '</span>' +
          '<span class="rname" title="' + h(a.app_name || a.app_key) + '">' + h(a.app_name || a.app_key) + '</span>' +
          '<span class="rbar"><i style="width:' + Math.max(3, sec / maxSec * 100) + '%"></i></span>' +
          '<span class="rdur">' + c.fmtDur(sec) + '</span>' +
          '<span class="rshare">' + pct.toFixed(1) + '%</span>' +
          '</div>';
      }).join("");
    }

    // 小时分布
    var hourChart = chartOf("apHour", "apHourChart");
    if (hourChart) {
      var hours = (hourly.hours || []);
      var vals = [], xs = [], tips = [];
      for (var i = 0; i < 24; i++) {
        var hr = hours[i] || { hour: i, seconds: 0, top: [] };
        xs.push(String(i).padStart(2, "0") + "时");
        vals.push(Math.round((hr.seconds || 0) / 60 * 10) / 10);
        tips.push(hr);
      }
      hourChart.setOption({
        backgroundColor: "transparent",
        animationDuration: 240,
        grid: { left: 38, right: 10, top: 12, bottom: 22 },
        tooltip: Object.assign({
          trigger: "axis",
          formatter: function (ps) {
            var hr = tips[ps[0].dataIndex];
            var s = ps[0].axisValue + " · " + core().fmtDur(hr.seconds || 0);
            if (hr.top && hr.top.length) {
              s += hr.top.map(function (t) { return "<br/>" + core().escapeHtml(t.app_name || t.app_key) + "：" + core().fmtMin(t.seconds || 0); }).join("");
            }
            return s;
          }
        }, tooltipStyle()),
        xAxis: {
          type: "category", data: xs,
          axisLine: { lineStyle: { color: ct().axisLine } },
          axisTick: { show: false },
          axisLabel: Object.assign({ interval: 2 }, axisText())
        },
        yAxis: {
          type: "value", name: "分钟", nameTextStyle: { color: ct().axisText, fontSize: 10 },
          axisLine: { show: false }, axisTick: { show: false },
          axisLabel: axisText(), splitLine: { lineStyle: { color: ct().split } }
        },
        series: [{
          type: "bar", data: vals, barMaxWidth: 14,
          itemStyle: {
            borderRadius: [4, 4, 0, 0],
            color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: "#35c8f0" }, { offset: 1, color: "rgba(53,200,240,.25)" }])
          }
        }]
      });
    }

    // 每日趋势（补齐区间内缺失日期）
    var trend = chartOf("apTrend", "apTrendChart");
    if (trend) {
      var map = {};
      (data.days || []).forEach(function (d) { map[d.day] = Number(d.seconds || 0); });
      var dateList = [];
      var cur = new Date(bounds.start + "T00:00:00");
      var end = new Date(bounds.end + "T00:00:00");
      for (var guard = 0; cur <= end && guard < 400; guard++) {
        var y = cur.getFullYear(), m = String(cur.getMonth() + 1).padStart(2, "0"), dd = String(cur.getDate()).padStart(2, "0");
        dateList.push(y + "-" + m + "-" + dd);
        cur.setDate(cur.getDate() + 1);
      }
      var xs2 = dateList.map(function (d) { return d.slice(5); });
      var vals2 = dateList.map(function (d) { return Math.round((map[d] || 0) / 60 * 10) / 10; });
      trend.setOption({
        backgroundColor: "transparent",
        animationDuration: 240,
        grid: { left: 38, right: 10, top: 12, bottom: 22 },
        tooltip: Object.assign({
          trigger: "axis",
          formatter: function (ps) {
            return ps[0].axisValue + " · " + core().fmtDur(vals2[ps[0].dataIndex] * 60);
          }
        }, tooltipStyle()),
        xAxis: {
          type: "category", data: xs2, boundaryGap: false,
          axisLine: { lineStyle: { color: ct().axisLine } },
          axisTick: { show: false },
          axisLabel: Object.assign({ hideOverlap: true, interval: Math.max(0, Math.ceil(xs2.length / 7) - 1) }, axisText())
        },
        yAxis: {
          type: "value", name: "分钟", nameTextStyle: { color: ct().axisText, fontSize: 10 },
          axisLine: { show: false }, axisTick: { show: false },
          axisLabel: axisText(), splitLine: { lineStyle: { color: ct().split } }
        },
        series: [{
          type: "line", smooth: 0.25, showSymbol: xs2.length <= 10, symbolSize: 5, data: vals2,
          lineStyle: { width: 2, color: "#3ddc97" }, itemStyle: { color: "#3ddc97" },
          areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: "rgba(61,220,151,.28)" }, { offset: 1, color: "rgba(61,220,151,0)" }]) }
        }]
      });
    }

    // 52 周活跃日历
    var calBox = $("apCalendar");
    if (calBox) {
      var dayMap = {};
      (calendar.days || []).forEach(function (d) { dayMap[d.day] = Number(d.seconds || 0); });
      var endStr = calendar.end || c.todayStr();
      var startStr = calendar.start || c.todayStr(-370);
      var d0 = new Date(startStr + "T00:00:00");
      var d1 = new Date(endStr + "T00:00:00");
      var html = "";
      var active = 0;
      for (var pad = 0; pad < d0.getDay(); pad++) html += '<span class="cal-cell other"></span>';
      var today = c.todayStr();
      var cd = new Date(d0.getTime());
      while (cd <= d1) {
        var key2 = cd.getFullYear() + "-" + String(cd.getMonth() + 1).padStart(2, "0") + "-" + String(cd.getDate()).padStart(2, "0");
        var sec2 = dayMap[key2] || 0;
        var lvl = sec2 <= 0 ? "" : (sec2 < 3600 ? " l1" : (sec2 < 10800 ? " l2" : (sec2 < 21600 ? " l3" : " l4")));
        if (sec2 > 0) active++;
        html += '<span class="cal-cell' + lvl + (key2 === today ? ' today' : '') + '" title="' + key2 + ' · ' + (sec2 > 0 ? c.fmtDur(sec2) : "无记录") + '"></span>';
        cd.setDate(cd.getDate() + 1);
      }
      calBox.innerHTML = html;
      $("apCalMeta").textContent = "活跃 " + active + " 天";
    }
  }

  // ============================================================
  // 系统诊断
  // ============================================================
  function initDiag() {
    var seg = $("dgDaysSeg");
    if (seg) seg.addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      Array.prototype.forEach.call(this.children, function (c) { c.classList.remove("on"); });
      b.classList.add("on");
      R.diag.days = Number(b.dataset.days);
      loadDiag();
    });
    var fseg = $("dgFilterSeg");
    if (fseg) fseg.addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      Array.prototype.forEach.call(this.children, function (c) { c.classList.remove("on"); });
      b.classList.add("on");
      R.diag.filter = b.dataset.filter;
      if (R.diag.data) renderDiag(R.diag.data);
    });
    var ref = $("dgRefresh");
    if (ref) ref.addEventListener("click", loadDiag);
  }

  function loadDiag() {
    var c = core();
    if (R.diag.loading) return;
    R.diag.loading = true;
    var meta = $("dgMeta");
    if (meta) meta.textContent = "诊断读取中…（Windows 事件日志）";
    c.api("/api/diagnostics?days=" + R.diag.days + hostParam())
      .then(function (d) { R.diag.loading = false; R.diag.data = d; R.diag.expanded = ""; renderDiag(d); })
      .catch(function (e) { R.diag.loading = false; if (meta) meta.textContent = "诊断失败：" + e.message; });
  }

  var LV_LABEL = { danger: "异常", warn: "注意", info: "信息", success: "成功" };

  function renderDiag(d) {
    var c = core();
    var boots = d.boot || {};
    var meta = $("dgMeta");
    if (meta) {
      var s = "最近 " + d.days + " 天 · 应用异常 " + (d.app_errors || []).length + " 类 · 时间线 " + (d.timeline || []).length + " 条";
      if (boots.boot_time) s += " · 上次开机 " + c.fmtDateTime(boots.boot_time);
      if (!d.available && d.error) s += " · " + d.error;
      meta.textContent = s;
    }

    // 异常应用
    var errBox = $("dgAppErrors");
    var errs = d.app_errors || [];
    $("dgErrMeta").textContent = errs.length + " 类";
    if (!errs.length) {
      errBox.innerHTML = '<div class="empty-state">' + (d.available ? "该时间段没有应用崩溃或无响应记录" : "无法读取系统事件日志") + '</div>';
    } else {
      errBox.innerHTML = errs.map(function (g, i) {
        var open = R.diag.expanded === (g.app || "");
        var evHtml = "";
        if (open) {
          evHtml = '<div class="err-events">' + (g.events || []).map(function (e) {
            return '<div class="err-event"><b>' + c.fmtDateTime(e.ts) + '</b>' + h(e.message || "") + '</div>';
          }).join("") + '</div>';
        }
        return '<div class="err-row" data-app="' + h(g.app || "") + '">' +
          '<div class="err-main">' +
          '<span class="proc-rank r' + Math.min(i + 1, 5) + '">' + (i + 1) + '</span>' +
          '<span class="err-name" title="' + h(g.app) + '">' + h(g.app) +
          '<small>' + h((g.providers || []).join(" · ")) + '</small></span>' +
          '<span class="err-count">' + g.count + ' 次</span>' +
          '</div>' +
          '<div class="err-event" style="margin-top:4px">最近：' + c.fmtDateTime(g.last_ts) + '</div>' +
          evHtml + '</div>';
      }).join("");
      errBox.onclick = function (e) {
        var row = e.target.closest(".err-row");
        if (!row) return;
        var app = row.dataset.app;
        R.diag.expanded = R.diag.expanded === app ? "" : app;
        renderDiag(R.diag.data);
      };
    }

    // 时间线
    var tl = (d.timeline || []).filter(function (e) {
      if (R.diag.filter === "system") return e.source === "windows";
      if (R.diag.filter === "vigil") return e.source === "vigil";
      return true;
    });
    var tbox = $("dgTimeline");
    if (!tl.length) {
      tbox.innerHTML = '<div class="empty-state">该时间段没有事件</div>';
    } else {
      tbox.innerHTML = tl.slice(0, 120).map(function (e) {
        var lv = e.level === "danger" || e.level === "error" ? "danger" : (e.level === "warn" || e.level === "warning" ? "warn" : "info");
        var t = c.fmtDateTime(e.ts);
        var srcBadge = e.source === "vigil"
          ? '<span class="badge vigil">Vigil</span>'
          : '<span class="badge sys">系统</span>';
        var lvBadge = '<span class="badge ' + lv + '">' + (LV_LABEL[lv] || "信息") + '</span>';
        return '<div class="tl-row ' + lv + '" data-ts="' + e.ts + '" data-title="' + h(e.title + (e.detail ? " · " + e.detail : "")) + '">' +
          '<span class="tl-dot"></span>' +
          '<span class="tl-time">' + t + '</span>' +
          '<span class="tl-title"><b>' + h(e.title || "事件") + '</b>' + h(e.detail || e.message || "") + '</span>' +
          '<span class="tl-tags">' + srcBadge + lvBadge + '</span>' +
          '</div>';
      }).join("");
      tbox.onclick = function (e) {
        var row = e.target.closest(".tl-row");
        if (!row) return;
        var ts = Number(row.dataset.ts);
        var title = row.dataset.title;
        c.api("/api/snapshots/near?ts=" + ts + "&window=480" + hostParam()).then(function (r) {
          var list = r.snapshots || [];
          if (!list.length) { c.toast("该时刻前后 8 分钟没有回溯快照", "warn"); return; }
          openNearby(ts, list, title);
        }).catch(function (err) { c.toast("查询附近快照失败：" + err.message, "err"); });
      };
    }
  }

  // ============================================================
  // 初始化与视图切换
  // ============================================================
  function init() {
    if (!window.VigilCore) return;
    initRealtime();
    initReplay();
    initApps();
    initDiag();

    var railSettings = $("railSettings");
    if (railSettings) railSettings.addEventListener("click", function () {
      var b = $("btnSettings");
      if (b) b.click();
    });
    var close = $("drawerClose");
    if (close) close.addEventListener("click", hideDrawer);
    var backdrop = $("drawerBackdrop");
    if (backdrop) backdrop.addEventListener("click", hideDrawer);
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && !$("drawer").hidden) hideDrawer();
    });
    window.addEventListener("resize", function () { resizeCharts(); });
  }

  function onShow(name) {
    R.view = name;
    if (name === "realtime" && !R.rt.data) loadRealtime();
    if (name === "replay" && !R.replay.data) loadReplay();
    if (name === "apps") loadApps();
    if (name === "diag") loadDiag();
    setTimeout(resizeCharts, 40);
  }

  function onHostChange() {
    R.rt.data = null;
    R.replay.data = null;
    R.diag.data = null;
    if (R.view === "realtime") loadRealtime();
    if (R.view === "replay") loadReplay();
    if (R.view === "apps") loadApps();
    if (R.view === "diag") loadDiag();
  }

  function pause() {
    if (R.rt.timer) { clearInterval(R.rt.timer); R.rt.timer = null; }
  }

  function refreshTheme() {
    Object.keys(R.charts).forEach(function (k) {
      try { R.charts[k].dispose(); } catch (e) { /* ignore */ }
      delete R.charts[k];
    });
    if (!core() || (core().state && core().state.locked)) return;
    if (R.view === "realtime") loadRealtime();
    if (R.view === "replay") loadReplay();
    if (R.view === "apps") loadApps();
    if (R.view === "diag") loadDiag();
  }

  window.VigilViews = { init: init, onShow: onShow, onHostChange: onHostChange, pause: pause, refreshTheme: refreshTheme };
})();