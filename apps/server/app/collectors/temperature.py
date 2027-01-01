"""CPU 温度探测（尽力而为）。

Windows 下没有统一的硬件温度接口：这里只读 ACPI 热区（MSAcpi_ThermalZoneTemperature），
读不到就保持 None，不阻塞采集、不反复重试（退避 30 分钟）。
非 Windows 平台走 psutil.sensors_temperatures()。
"""
from __future__ import annotations

import platform
import subprocess
import threading
import time

IS_WINDOWS = platform.system() == "Windows"

_PS_CMD = (
    "Get-CimInstance -Namespace root/WMI -ClassName MSAcpi_ThermalZoneTemperature "
    "-ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty CurrentTemperature"
)


def _read_once() -> float | None:
    if IS_WINDOWS:
        try:
            flags = getattr(subprocess, "CREATE_NO_WINDOW", 0)
            out = subprocess.run(
                ["powershell", "-NoProfile", "-NonInteractive", "-Command", _PS_CMD],
                capture_output=True, text=True, timeout=8, creationflags=flags,
            ).stdout.strip()
            if not out:
                return None
            kelvin10 = float(out.splitlines()[0].strip())
            temp = kelvin10 / 10.0 - 273.15
            if 0.0 < temp < 130.0:
                return round(temp, 1)
        except Exception:
            return None
        return None
    try:
        import psutil
        sensors = getattr(psutil, "sensors_temperatures", lambda: {})() or {}
        for name in ("coretemp", "k10temp", "cpu_thermal", "acpitz"):
            for entry in sensors.get(name, []):
                cur = getattr(entry, "current", None)
                if cur is not None:
                    return round(float(cur), 1)
    except Exception:
        pass
    return None


class TemperatureProbe(threading.Thread):
    """后台探测线程：可用时 60s 刷新一次，不可用时退避 30 分钟。"""

    daemon = True

    def __init__(self, interval_sec: float = 60.0, backoff_sec: float = 1800.0):
        super().__init__(name="temp-probe")
        self.interval = interval_sec
        self.backoff = backoff_sec
        self._stop = threading.Event()
        self._value: float | None = None
        self._checked_at = 0.0

    def value(self) -> float | None:
        return self._value

    def stop(self) -> None:
        self._stop.set()

    def run(self) -> None:
        while not self._stop.is_set():
            v = _read_once()
            self._value = v
            self._checked_at = time.time()
            self._stop.wait(self.interval if v is not None else self.backoff)