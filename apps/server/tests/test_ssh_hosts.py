"""Unit tests for the self-contained SSH host registry (no network, no DB)."""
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

from app import ssh_hosts  # noqa: E402


class SshHostsTest(unittest.TestCase):
    def _write(self, text: str) -> Path:
        path = Path(tempfile.mkdtemp(prefix="vigil-hosts-")) / "remote.env"
        path.write_text(text, encoding="utf-8")
        return path

    def test_parse_env_file(self):
        p = self._write(
            "# comment\n"
            "REMOTE_PROD_NAME=web-01\n"
            "REMOTE_PROD_HOST=192.0.2.10\n"
            "REMOTE_PROD_USER=ops\n"
            "REMOTE_PROD_PASSWORD='secret value'\n"
            "REMOTE_PROD_PORT=2222\n"
            "REMOTE_PROD_ENABLED=false\n"
            "export REMOTE_EDGE_HOST=192.0.2.11\n"
        )
        hosts, problems = ssh_hosts.load_hosts(p)
        # prod is disabled but still listed; edge has no password/key -> problem
        self.assertEqual(len(hosts), 2)
        prod = next(h for h in hosts if h["id"] == "prod")
        self.assertEqual(prod["name"], "web-01")
        self.assertEqual(prod["host"], "192.0.2.10")
        self.assertEqual(prod["user"], "ops")
        self.assertEqual(prod["password"], "secret value")
        self.assertEqual(prod["port"], 2222)
        self.assertFalse(prod["enabled"])
        edge = next(h for h in hosts if h["id"] == "edge")
        self.assertTrue(edge["enabled"])
        self.assertEqual(edge["user"], "root")
        self.assertTrue(any("edge" in x for x in problems))

    def test_public_host_hides_password(self):
        host = {"id": "a", "name": "a", "host": "192.0.2.1", "user": "root",
                "password": "pw", "port": 22, "group": "g", "note": "", "enabled": True}
        pub = ssh_hosts.public_host(host)
        self.assertNotIn("password", pub)
        self.assertEqual(pub["host"], "192.0.2.1")

    def test_find_host_by_id_or_address(self):
        hosts = [{"id": "prod", "host": "192.0.2.10"}, {"id": "edge", "host": "192.0.2.11"}]
        self.assertEqual(ssh_hosts.find_host(hosts, "PROD")["host"], "192.0.2.10")
        self.assertEqual(ssh_hosts.find_host(hosts, "192.0.2.11")["id"], "edge")
        self.assertIsNone(ssh_hosts.find_host(hosts, "missing"))

    def test_missing_file_reports_problem(self):
        hosts, problems = ssh_hosts.load_hosts(Path(tempfile.gettempdir()) / "does-not-exist-vigil.env")
        self.assertEqual(hosts, [])
        self.assertTrue(problems)


if __name__ == "__main__":
    unittest.main(verbosity=2)
