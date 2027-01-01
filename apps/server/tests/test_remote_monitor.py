"""远程 Linux 探针解析器单测（不连接真实主机，不写数据库）。

运行：
    .venv\\Scripts\\python.exe tests\\test_remote_monitor.py
"""
from __future__ import annotations

import os
import sys
import tempfile
import unittest
from pathlib import Path

os.environ.setdefault("VIGIL_HOME", tempfile.mkdtemp(prefix="vigil-test-"))
ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from app.remote_monitor import parse_probe, split_sections  # noqa: E402

SAMPLE = r"""@@META@@
ecs-test-01
Linux 5.15.0-91-generic
OS=Ubuntu 22.04.5 LTS
UPTIME 123456
NPROC 8
LOAD 0.53 0.61 0.70
CLK 100
RUNNING 2
CONNS 5
@@MEM@@
MemTotal:        8192000 kB
MemFree:         1000000 kB
MemAvailable:    2097152 kB
Buffers:          100000 kB
Cached:           500000 kB
SwapTotal:       1048576 kB
SwapFree:         524288 kB
SReclaimable:      20000 kB
@@DF@@
/dev/sda1 100000 25000 75000 25% /
@@PS@@
100 1 root 102400 12 300 java /usr/bin/java -jar app.jar
200 1 root 2048 1 50 bash -bash
@@DISKS@@
sda
nvme0n1
@@TS1@@
1000000000000000000
@@STAT1@@
cpu  100 0 100 800 0 0 0 0
cpu0 100 0 100 800 0 0 0 0
cpu1 50 0 50 300 0 0 0 0
@@NET1@@
eth0: 1000 10 0 0 0 0 0 0 500 5 0 0 0 0 0 0
@@DSTAT1@@
   8 0 sda 10 0 100 0 20 0 200 0 0 0 0
 259 0 nvme0n1 1 0 10 0 2 0 20 0 0 0 0
@@PSTAT1@@
100 10 5
200 0 0
@@TS2@@
1000000000500000000
@@STAT2@@
cpu  150 0 150 900 0 0 0 0
cpu0 150 0 150 900 0 0 0 0
cpu1 100 0 100 300 0 0 0 0
@@NET2@@
eth0: 2000 10 0 0 0 0 0 0 1500 5 0 0 0 0 0 0
@@DSTAT2@@
   8 0 sda 10 0 300 0 20 0 400 0 0 0 0
 259 0 nvme0n1 1 0 10 0 2 0 20 0 0 0 0
@@PSTAT2@@
100 15 10
200 0 0
@@TEMP@@
45000
@@FREQ@@
2400.000
@@FREQ2@@
@@PORTS@@
tcp LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:(("sshd",pid=1234,fd=3))
udp UNCONN 0 0 127.0.0.53%lo:53 0.0.0.0:* users:(("systemd-resolve",pid=515,fd=13))
tcp LISTEN 0 128 [::]:8080 [::]:* users:(("nginx",pid=2222,fd=6))
tcp 0 0 127.0.0.1:3306 0.0.0.0:* LISTEN 3333/mysqld
@@END@@
"""


class ParseProbeTest(unittest.TestCase):
    def setUp(self):
        self.parsed = parse_probe(SAMPLE, ts=1700000000)
        self.assertIsNotNone(self.parsed)
        self.sample = self.parsed["sample"]
        self.meta = self.parsed["meta"]

    def test_meta(self):
        self.assertEqual(self.meta["hostname"], "ecs-test-01")
        self.assertEqual(self.meta["os"], "Ubuntu 22.04.5 LTS")
        self.assertEqual(self.meta["uptime_sec"], 123456)
        self.assertEqual(self.meta["cpu_count"], 8)
        self.assertAlmostEqual(self.meta["load1"], 0.53)
        self.assertEqual(self.meta["clk_tck"], 100.0)

    def test_cpu(self):
        # 整机：idle 800→900, total 1000→1200 → busy 50%
        self.assertAlmostEqual(self.sample["cpu_pct"], 50.0)
        # 逐核：cpu0 50%，cpu1 100%
        self.assertEqual(len(self.sample["cpu_cores"]), 2)
        self.assertAlmostEqual(self.sample["cpu_cores"][0], 50.0)
        self.assertAlmostEqual(self.sample["cpu_cores"][1], 100.0)

    def test_memory(self):
        self.assertEqual(self.sample["mem_total"], 8192000 * 1024)
        self.assertEqual(self.sample["mem_used"], (8192000 - 2097152) * 1024)
        self.assertAlmostEqual(self.sample["mem_pct"], 74.4, places=1)
        self.assertAlmostEqual(self.sample["swap_pct"], 50.0)
        self.assertEqual(self.sample["cache_bytes"], (100000 + 500000 + 20000) * 1024)
        self.assertEqual(self.sample["commit_pct"], 0.0)

    def test_disk_net_io(self):
        self.assertEqual(self.sample["disk_pct"], 25.0)
        self.assertEqual(self.sample["disk_free"], 75000 * 1024)
        self.assertAlmostEqual(self.sample["net_recv_bps"], 2000.0)
        self.assertAlmostEqual(self.sample["net_sent_bps"], 2000.0)
        # 200 sectors read * 512 / 0.5s = 204800 B/s
        self.assertAlmostEqual(self.sample["disk_read_bps"], 204800.0, places=0)
        self.assertAlmostEqual(self.sample["disk_write_bps"], 204800.0, places=0)
        self.assertEqual(self.sample["procs_total"], 2)
        self.assertEqual(self.sample["procs_running"], 2)
        self.assertEqual(self.sample["net_conns"], 5)

    def test_processes(self):
        procs = {p["pid"]: p for p in self.parsed["processes"]}
        self.assertIn(100, procs)
        self.assertAlmostEqual(procs[100]["cpu_pct"], 20.0)
        self.assertEqual(procs[100]["mem_rss"], 102400 * 1024)
        self.assertEqual(procs[100]["threads"], 12)
        self.assertEqual(procs[100]["username"], "root")
        self.assertEqual(procs[100]["name"], "java")
        self.assertEqual(procs[100]["parent_name"], "")
        self.assertAlmostEqual(procs[200]["cpu_pct"], 0.0)

    def test_temp_freq(self):
        self.assertEqual(self.sample["temp_cpu"], 45.0)
        self.assertEqual(self.sample["cpu_freq"], 2400.0)

    def test_ports(self):
        ports = {(p["proto"], p["port"]): p for p in self.parsed["ports"]}
        self.assertIn(("tcp", 22), ports)
        self.assertEqual(ports[("tcp", 22)]["ip"], "0.0.0.0")
        self.assertEqual(ports[("tcp", 22)]["pid"], 1234)
        self.assertEqual(ports[("tcp", 22)]["name"], "sshd")
        self.assertIn(("udp", 53), ports)
        self.assertEqual(ports[("udp", 53)]["ip"], "127.0.0.53")
        self.assertIn(("tcp", 8080), ports)
        self.assertEqual(ports[("tcp", 8080)]["ip"], "::")
        self.assertIn(("tcp", 3306), ports)
        self.assertEqual(ports[("tcp", 3306)]["pid"], 3333)
        self.assertEqual(ports[("tcp", 3306)]["name"], "mysqld")

    def test_bad_output(self):
        self.assertIsNone(parse_probe("no markers here"))
        self.assertIsNone(parse_probe(""))
        self.assertEqual(split_sections("@@A@@\nx\n@@B@@\ny"), {"A": "x", "B": "y"})


if __name__ == "__main__":
    unittest.main(verbosity=2)
