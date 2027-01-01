"""前端 DOM id 一致性检查。

检查 app.js 引用的 DOM id 与 web/index.html 中的 id 是否一致（防止前端渲染中途报错）。

用法：
    python tests\\dom_ids_check.py
"""
from __future__ import annotations

import re
import sys
from pathlib import Path

BASE_DIR = Path(__file__).resolve().parents[1]
HTML = BASE_DIR / "web" / "index.html"
JS = BASE_DIR / "web" / "js" / "app.js"

# 只匹配 $("#id") / $('id') 形式，排除 $("#...") 之外的字符串
JS_ID_RE = re.compile(r"""\$\(\s*['"]([A-Za-z0-9_\-]+)['"]\s*\)""")
HTML_ID_RE = re.compile(r"""\bid\s*=\s*['"]([A-Za-z0-9_\-]+)['"]""")
# JS 里用 data-* 选择器拿到的元素 id（如 side-tab / infoSeg 的按钮）
DATA_PANE_RE = re.compile(r"""dataset\.([A-Za-z]+)""")
HTML_DATA_RE = re.compile(r"""data-([a-z-]+)\s*=\s*['"]([^'"]*)['"]""")
# 字符串字面量里直接写的 id（syncSliders 的映射表等）
JS_LITERAL_ID_RE = re.compile(r"""['"]([A-Za-z][A-Za-z0-9_]{2,})['"]""")


def main() -> int:
    html = HTML.read_text(encoding="utf-8")
    js = JS.read_text(encoding="utf-8")

    html_ids = set(HTML_ID_RE.findall(html))
    js_ids = set(JS_ID_RE.findall(js))

    missing = sorted(js_ids - html_ids)
    print(f"HTML id 总数: {len(html_ids)}  |  JS 直接引用: {len(js_ids)}")

    # 字符串字面量里的 id 也要能在 HTML 找到（排除明显的非 id 词）
    ignore = {
        "auto_guard", "sample_retention_days", "mem_pct", "cpu_pct", "disk_pct", "net_recv_bps",
        "net_sent_bps", "commit_pct", "cache_bytes", "handle_count", "standby_purge_enabled",
        "predict_only_when_busy", "cleanup_cpu_gate_pct", "ports_snapshot", "protected_processes",
        "interval_sec", "emergency_threshold_pct", "emergency_cooldown_min", "deep_threshold_pct",
        "predict_threshold_pct", "deep_cooldown_min", "light_cooldown_min", "unknown", "idle",
        "off", "healthy", "cooldown", "acted", "watch", "ok", "err", "warn", "info", "success",
        "danger", "closed", "open", "none", "json", "utf-8", "GET", "POST", "PUT", "DELETE",
    }
    literal_ids = set(JS_LITERAL_ID_RE.findall(js)) - ignore
    # 只把「看起来像本文档 id」的（能在 HTML 里找到或明显是驼峰 id 风格）算作引用
    literal_missing = sorted(i for i in literal_ids if i not in html_ids and "_" not in i)

    if missing:
        print("\n[FAIL] JS 引用了 HTML 中不存在的 id:")
        for i in missing:
            print(f"   - {i}")
    if literal_missing:
        print("\n[WARN] JS 字符串里疑似 id 但 HTML 中没有:")
        for i in literal_missing:
            print(f"   - {i}")

    # data-pane 目标必须存在
    pane_missing = []
    for attr, value in HTML_DATA_RE.findall(html):
        if attr == "pane" and value and value not in html_ids:
            pane_missing.append(value)
    if pane_missing:
        print("\n[FAIL] data-pane 指向了不存在的元素:")
        for p in sorted(set(pane_missing)):
            print(f"   - {p}")

    ok = not missing and not pane_missing
    print(f"\n=== {'通过' if ok else '未通过'} ===")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
