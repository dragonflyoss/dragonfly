#!/usr/bin/env python3
"""Unit tests for hack/perf/publish_results.py."""

from __future__ import annotations

import json
import tempfile
import unittest
from pathlib import Path

from publish_results import (
    build_payload,
    parse_bytes,
    parse_dfbench_report,
    parse_go_duration_sec,
    render_markdown_summary,
)

SAMPLE_FILE_BENCH = """
Downloading http://file-server.dragonfly-system.svc/1g?tag=dfget&uuid=8d2b on 3 peers ...
Downloaded 1g: 3/3 succeeded in 14.2s

file-bench

  Run             1g on 3 peers by dfget, 14.2s
  Target          http://file-server.dragonfly-system.svc/1g?tag=dfget&uuid=8d2b

  Downloads       3 total, 3 succeeded
  Failed          0 of 3 (0.00%)

  Latency (ms)          min      avg      med    p(90)    p(95)    p(99)      max
    download        5102.44  5231.18  5188.90  6011.72  6320.15  6480.31  6480.31

  Traffic         3.0 GiB total, 1.0 GiB back-to-source, 2.0 GiB remote peer, 0 B local peer
  Back to source  33.33%
  Metrics         4 of 4 peers and seed peers read

  Result          PASSED, ✓ download failed rate<0.01
"""

SAMPLE_DFGET_BENCH = """
dfget-bench

  Run             10m by 10 dfget on client-0, random, 2m5s
  Target          http://file-server.dragonfly-system.svc/10m?tag=dfget&uuid=1111

  Downloads       10 total, 9 succeeded
  Failed          1 of 10 (10.00%)

  Latency (ms)          min      avg      med    p(90)    p(95)    p(99)      max
    download        120.10   312.55   320.42   393.01   400.74   411.30   411.30

  Traffic         90 MiB total, 90 MiB back-to-source, 0 B remote peer, 0 B local peer
  Back to source  100.00%
  Throughput      10.40 Gbps downloaded by the dfdaemon
  Metrics         1 of 1 peer read

  Result          FAILED, ✗ download failed rate<0.01
"""


class PublishResultsTest(unittest.TestCase):
    def test_parse_bytes(self) -> None:
        self.assertEqual(parse_bytes("0 B"), 0)
        self.assertEqual(parse_bytes("1.0 GiB"), 1024**3)
        self.assertEqual(parse_bytes("10 MiB"), 10 * 1024**2)
        self.assertEqual(parse_bytes("512 KiB"), 512 * 1024)

    def test_parse_go_duration_sec(self) -> None:
        self.assertAlmostEqual(parse_go_duration_sec("14.2s") or 0.0, 14.2)
        self.assertAlmostEqual(parse_go_duration_sec("2m5s") or 0.0, 125.0)
        self.assertAlmostEqual(parse_go_duration_sec("1h2m3s") or 0.0, 3723.0)
        self.assertIsNone(parse_go_duration_sec("not-a-duration"))

    def test_parse_file_bench(self) -> None:
        p = parse_dfbench_report(SAMPLE_FILE_BENCH)
        self.assertEqual(p["status"], "PASS")
        self.assertAlmostEqual(p["elapsed_sec"], 14.2)
        self.assertEqual(p["total_ops"], 3)
        self.assertEqual(p["succeeded_ops"], 3)
        self.assertEqual(p["failed_ops"], 0)
        self.assertAlmostEqual(p["latency_avg_ms"], 5231.18)
        self.assertAlmostEqual(p["latency_p99_ms"], 6480.31)
        self.assertEqual(p["traffic_total_bytes"], 3 * 1024**3)
        self.assertEqual(p["traffic_back_to_source_bytes"], 1024**3)
        self.assertEqual(p["traffic_remote_peer_bytes"], 2 * 1024**3)
        self.assertEqual(p["traffic_local_peer_bytes"], 0)
        self.assertAlmostEqual(p["back_to_source_pct"], 33.33)
        # Derived aggregate throughput: 3 GiB * 8 / 1e9 / 14.2s ≈ 1.815 Gbps
        self.assertAlmostEqual(p["throughput_gbps"], 1.8152, places=3)

    def test_parse_dfget_bench(self) -> None:
        p = parse_dfbench_report(SAMPLE_DFGET_BENCH)
        self.assertEqual(p["status"], "FAIL")
        self.assertAlmostEqual(p["elapsed_sec"], 125.0)
        self.assertEqual(p["total_ops"], 10)
        self.assertEqual(p["succeeded_ops"], 9)
        self.assertEqual(p["failed_ops"], 1)
        self.assertAlmostEqual(p["failed_pct"], 10.0)
        self.assertAlmostEqual(p["throughput_gbps"], 10.40)

    def test_build_payload_and_summary(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "cases").mkdir()
            (root / "reports").mkdir()
            (root / "reports" / "file-1g.txt").write_text(SAMPLE_FILE_BENCH, encoding="utf-8")
            (root / "cases" / "01-file-1g.json").write_text(
                json.dumps(
                    {
                        "case_key": "file-bench:1g",
                        "suite": "file-bench",
                        "target": "1g",
                        "mode": "",
                        "peers": 3,
                        "concurrency": None,
                        "exit_code": 0,
                        "report_file": "reports/file-1g.txt",
                    }
                ),
                encoding="utf-8",
            )
            (root / "meta.json").write_text(
                json.dumps(
                    {
                        "id": "gh-12345-1",
                        "repo": "dragonflyoss/dragonfly",
                        "ref_name": "main",
                        "git_sha": "0123456789abcdef0123456789abcdef01234567",
                        "dragonfly_version": "v2.5.4-1-g0123456",
                        "client_version": "v1.5.14",
                        "event_name": "push",
                        "workflow_run_id": 12345,
                        "workflow_run_url": "https://github.com/dragonflyoss/dragonfly/actions/runs/12345",
                        "runner_label": "cncf-ubuntu-24-96-x86",
                        "runner_os": "linux",
                        "runner_arch": "amd64",
                        "runner_cpus": 24,
                        "runner_memory_bytes": 96 * 1024**3,
                        "k8s_peers": 3,
                        "k8s_seeds": 1,
                        "started_at": "2026-12-17T06:00:00Z",
                        "finished_at": "2026-12-17T06:10:00Z",
                    }
                ),
                encoding="utf-8",
            )

            run_row, case_rows = build_payload(root, published=True)
            self.assertEqual(run_row["status"], "PASS")
            self.assertEqual(run_row["git_short_sha"], "0123456")
            self.assertEqual(len(case_rows), 1)
            self.assertEqual(case_rows[0]["case_key"], "file-bench:1g")

            md = render_markdown_summary(run_row, case_rows)
            self.assertIn("file-bench:1g", md)
            self.assertIn("5231.18", md)


if __name__ == "__main__":
    unittest.main()
