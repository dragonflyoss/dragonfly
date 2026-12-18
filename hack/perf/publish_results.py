#!/usr/bin/env python3
"""Parse dfbench text reports from a CI perf run, emit JSON/Markdown summaries,
and optionally upsert results into Supabase schema `dfperf`.

Standard library only (Python 3.10+).
"""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
import urllib.error
import urllib.request
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

DB_SCHEMA = "dfperf"

UNIT_MULTIPLIERS: dict[str, int] = {
    "B": 1,
    "KB": 1000,
    "MB": 1000**2,
    "GB": 1000**3,
    "TB": 1000**4,
    "KIB": 1024,
    "MIB": 1024**2,
    "GIB": 1024**3,
    "TIB": 1024**4,
}


class PublishError(Exception):
    pass


def eprint(*args: Any) -> None:
    print(*args, file=sys.stderr)


def parse_bytes(text: str) -> int | None:
    m = re.search(r"([0-9]+(?:\.[0-9]+)?)\s*([KMGT]?i?B)\b", text.strip(), re.IGNORECASE)
    if not m:
        return None
    val = float(m.group(1))
    unit = m.group(2).upper()
    mult = UNIT_MULTIPLIERS.get(unit)
    if mult is None:
        return None
    return int(round(val * mult))


def parse_go_duration_sec(text: str) -> float | None:
    """Parse durations formatted by util.FormatSeconds, e.g. '14.2s', '2m3s', '1h2m3s'."""
    s = text.strip()
    if not s:
        return None
    total = 0.0
    pos = 0
    for m in re.finditer(r"([0-9]+(?:\.[0-9]+)?)(ms|h|m|s)", s):
        if m.start() != pos:
            return None
        val = float(m.group(1))
        unit = m.group(2)
        if unit == "h":
            total += val * 3600.0
        elif unit == "m":
            total += val * 60.0
        elif unit == "s":
            total += val
        elif unit == "ms":
            total += val / 1000.0
        pos = m.end()
    return total if pos == len(s) and pos > 0 else None


def parse_dfbench_report(raw: str) -> dict[str, Any]:
    """Parse the standardized report printed by dfbench (file-bench, dfget-bench,
    image-bench) or proxy-bench (k6)."""
    parsed: dict[str, Any] = {
        "status": None,
        "elapsed_sec": None,
        "total_ops": 0,
        "succeeded_ops": 0,
        "failed_ops": 0,
        "failed_pct": 0.0,
        "latency_min_ms": None,
        "latency_avg_ms": None,
        "latency_med_ms": None,
        "latency_p90_ms": None,
        "latency_p95_ms": None,
        "latency_p99_ms": None,
        "latency_max_ms": None,
        "traffic_total_bytes": None,
        "traffic_back_to_source_bytes": None,
        "traffic_remote_peer_bytes": None,
        "traffic_local_peer_bytes": None,
        "back_to_source_pct": None,
        "throughput_gbps": None,
    }

    lines = raw.splitlines()
    in_latency = False

    for line in lines:
        stripped = line.strip()
        if not stripped:
            in_latency = False
            continue

        # Run row: "... , 14.2s" or "... , 2m5s"
        if stripped.startswith("Run "):
            parts = stripped.rsplit(",", 1)
            if len(parts) == 2:
                parsed["elapsed_sec"] = parse_go_duration_sec(parts[1].strip())
            continue

        # Downloads / Pulls / Requests row
        m_ops = re.match(
            r"^(?:Downloads|Pulls)\s+([0-9,]+)\s+total,\s+([0-9,]+)\s+succeeded",
            stripped,
        )
        if m_ops:
            parsed["total_ops"] = int(m_ops.group(1).replace(",", ""))
            parsed["succeeded_ops"] = int(m_ops.group(2).replace(",", ""))
            continue

        m_req = re.match(r"^Requests\s+([0-9,]+)\s+total", stripped)
        if m_req:
            parsed["total_ops"] = int(m_req.group(1).replace(",", ""))
            continue

        # Failed row: "Failed 0 of 10 (0.00%)"
        m_fail = re.match(
            r"^Failed\s+([0-9,]+)\s+of\s+([0-9,]+)\s+\(([0-9.]+)%\)",
            stripped,
        )
        if m_fail:
            failed = int(m_fail.group(1).replace(",", ""))
            total = int(m_fail.group(2).replace(",", ""))
            parsed["failed_ops"] = failed
            if parsed["total_ops"] == 0:
                parsed["total_ops"] = total
            if parsed["succeeded_ops"] == 0 and total >= failed:
                parsed["succeeded_ops"] = total - failed
            parsed["failed_pct"] = float(m_fail.group(3))
            continue

        # Latency header
        if stripped.startswith("Latency (ms)"):
            in_latency = True
            continue

        if in_latency:
            # Matches "download", "pull", or "request" row with 7 numeric columns:
            # min, avg, med, p(90), p(95), p(99), max
            m_lat = re.match(
                r"^(download|pull|request)\s+"
                r"([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)$",
                stripped,
            )
            if m_lat:
                # For proxy-bench ("request" + "download"), prefer "request" if already set?
                # No, capture first matching primary row ("download" / "pull" / "request").
                if parsed["latency_avg_ms"] is None:
                    parsed["latency_min_ms"] = float(m_lat.group(2))
                    parsed["latency_avg_ms"] = float(m_lat.group(3))
                    parsed["latency_med_ms"] = float(m_lat.group(4))
                    parsed["latency_p90_ms"] = float(m_lat.group(5))
                    parsed["latency_p95_ms"] = float(m_lat.group(6))
                    parsed["latency_p99_ms"] = float(m_lat.group(7))
                    parsed["latency_max_ms"] = float(m_lat.group(8))
            continue

        # Traffic row:
        # "Traffic 10.0 GiB total, 1.0 GiB back-to-source, 9.0 GiB remote peer, 0 B local peer"
        if stripped.startswith("Traffic "):
            m_t = re.search(r"([0-9.]+\s*[KMGT]?i?B)\s+total", stripped, re.IGNORECASE)
            m_b = re.search(r"([0-9.]+\s*[KMGT]?i?B)\s+back-to-source", stripped, re.IGNORECASE)
            m_r = re.search(r"([0-9.]+\s*[KMGT]?i?B)\s+remote peer", stripped, re.IGNORECASE)
            m_l = re.search(r"([0-9.]+\s*[KMGT]?i?B)\s+local peer", stripped, re.IGNORECASE)
            if m_t:
                parsed["traffic_total_bytes"] = parse_bytes(m_t.group(1))
            if m_b:
                parsed["traffic_back_to_source_bytes"] = parse_bytes(m_b.group(1))
            if m_r:
                parsed["traffic_remote_peer_bytes"] = parse_bytes(m_r.group(1))
            if m_l:
                parsed["traffic_local_peer_bytes"] = parse_bytes(m_l.group(1))
            continue

        # Back to source row: "Back to source 10.00%"
        m_bts = re.match(r"^Back to source\s+([0-9.]+)%", stripped)
        if m_bts:
            parsed["back_to_source_pct"] = float(m_bts.group(1))
            continue

        # Throughput row: "Throughput 10.40 Gbps downloaded by the dfdaemon"
        # or proxy-bench: "Throughput 468.7 GiB received, 67.10 Gbps"
        if stripped.startswith("Throughput "):
            m_gbps = re.search(r"([0-9.]+)\s+Gbps", stripped)
            if m_gbps:
                parsed["throughput_gbps"] = float(m_gbps.group(1))
            continue

        # Result row: "Result PASSED, ..." or "Result FAILED, ..."
        m_res = re.match(r"^Result\s+(PASSED|FAILED)\b", stripped)
        if m_res:
            parsed["status"] = "PASS" if m_res.group(1) == "PASSED" else "FAIL"
            continue

    # Derive aggregate throughput in Gbps when not explicitly printed (e.g. file-bench / image-bench).
    if (
        parsed["throughput_gbps"] is None
        and parsed["traffic_total_bytes"]
        and parsed["elapsed_sec"]
        and parsed["elapsed_sec"] > 0
    ):
        parsed["throughput_gbps"] = round(
            (parsed["traffic_total_bytes"] * 8.0) / 1e9 / parsed["elapsed_sec"],
            4,
        )

    return parsed


def normalize_ts(value: str) -> str:
    raw = value.strip()
    dt = datetime.fromisoformat(raw.replace("Z", "+00:00"))
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def build_payload(results_dir: Path, published: bool) -> tuple[dict[str, Any], list[dict[str, Any]]]:
    meta_path = results_dir / "meta.json"
    if not meta_path.is_file():
        raise PublishError(f"missing {meta_path}")
    meta = json.loads(meta_path.read_text(encoding="utf-8"))

    run_id = meta.get("id")
    if not isinstance(run_id, str) or not run_id:
        raise PublishError("meta.json missing 'id'")

    cases_dir = results_dir / "cases"
    if not cases_dir.is_dir():
        raise PublishError(f"missing cases directory: {cases_dir}")

    case_rows: list[dict[str, Any]] = []
    for desc_path in sorted(cases_dir.glob("*.json")):
        desc = json.loads(desc_path.read_text(encoding="utf-8"))
        report_file = desc.get("report_file")
        raw_report = ""
        if report_file:
            rp = Path(report_file)
            if not rp.is_absolute():
                rp = results_dir / rp
            if rp.is_file():
                raw_report = rp.read_text(encoding="utf-8", errors="replace")

        parsed = parse_dfbench_report(raw_report) if raw_report else parse_dfbench_report("")
        exit_code = int(desc.get("exit_code", 1))
        status = parsed["status"]
        if status is None:
            status = "PASS" if exit_code == 0 else "FAIL"
        elif exit_code != 0:
            status = "FAIL"

        case_rows.append(
            {
                "run_id": run_id,
                "case_key": desc["case_key"],
                "suite": desc["suite"],
                "target": desc["target"],
                "mode": desc.get("mode") or "",
                "peers": desc.get("peers"),
                "concurrency": desc.get("concurrency"),
                "status": status,
                "elapsed_sec": parsed["elapsed_sec"],
                "total_ops": parsed["total_ops"],
                "succeeded_ops": parsed["succeeded_ops"],
                "failed_ops": parsed["failed_ops"],
                "failed_pct": parsed["failed_pct"],
                "latency_min_ms": parsed["latency_min_ms"],
                "latency_avg_ms": parsed["latency_avg_ms"],
                "latency_med_ms": parsed["latency_med_ms"],
                "latency_p90_ms": parsed["latency_p90_ms"],
                "latency_p95_ms": parsed["latency_p95_ms"],
                "latency_p99_ms": parsed["latency_p99_ms"],
                "latency_max_ms": parsed["latency_max_ms"],
                "traffic_total_bytes": parsed["traffic_total_bytes"],
                "traffic_back_to_source_bytes": parsed["traffic_back_to_source_bytes"],
                "traffic_remote_peer_bytes": parsed["traffic_remote_peer_bytes"],
                "traffic_local_peer_bytes": parsed["traffic_local_peer_bytes"],
                "back_to_source_pct": parsed["back_to_source_pct"],
                "throughput_gbps": parsed["throughput_gbps"],
                "raw_report": raw_report or None,
            }
        )

    if not case_rows:
        raise PublishError(f"no case descriptors found under {cases_dir}")

    all_passed = all(c["status"] == "PASS" for c in case_rows)
    run_row: dict[str, Any] = {
        "id": run_id,
        "repo": meta.get("repo") or "dragonflyoss/dragonfly",
        "ref_name": meta["ref_name"],
        "git_sha": meta["git_sha"],
        "git_short_sha": meta.get("git_short_sha") or meta["git_sha"][:7],
        "dragonfly_version": meta.get("dragonfly_version"),
        "client_version": meta.get("client_version"),
        "event_name": meta.get("event_name") or "workflow_dispatch",
        "workflow_run_id": meta.get("workflow_run_id"),
        "workflow_run_url": meta.get("workflow_run_url"),
        "runner_label": meta.get("runner_label") or "unknown",
        "runner_os": meta.get("runner_os"),
        "runner_arch": meta.get("runner_arch"),
        "runner_cpus": meta.get("runner_cpus"),
        "runner_memory_bytes": meta.get("runner_memory_bytes"),
        "k8s_peers": meta.get("k8s_peers"),
        "k8s_seeds": meta.get("k8s_seeds"),
        "cluster_mode": meta.get("cluster_mode") or "kind-with-manager",
        "status": "PASS" if all_passed else "FAIL",
        "started_at": normalize_ts(meta["started_at"]),
        "finished_at": normalize_ts(meta["finished_at"]),
        "metadata": meta.get("metadata") or {},
        "published": published,
    }
    return run_row, case_rows


def render_markdown_summary(run_row: dict[str, Any], case_rows: list[dict[str, Any]]) -> str:
    def fmt_num(val: float | None, suffix: str = "") -> str:
        if val is None:
            return "-"
        return f"{val:.2f}{suffix}"

    lines = [
        f"## Dragonfly Performance Benchmark ({run_row['status']})",
        "",
        f"- **Run ID**: `{run_row['id']}`",
        f"- **Ref**: `{run_row['ref_name']}` (`{run_row['git_short_sha']}`)",
        f"- **Versions**: dragonfly `{run_row.get('dragonfly_version') or '-'}` / client `{run_row.get('client_version') or '-'}`",
        f"- **Runner**: `{run_row['runner_label']}` ({run_row.get('k8s_peers') or '-'} peers, {run_row.get('k8s_seeds') or '-'} seed)",
        "",
        "| Case | Status | Avg (ms) | Med (ms) | P95 (ms) | P99 (ms) | Throughput (Gbps) | Back-to-source | Failed |",
        "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |",
    ]
    for c in case_rows:
        lines.append(
            f"| `{c['case_key']}` | {c['status']} | "
            f"{fmt_num(c['latency_avg_ms'])} | {fmt_num(c['latency_med_ms'])} | "
            f"{fmt_num(c['latency_p95_ms'])} | {fmt_num(c['latency_p99_ms'])} | "
            f"{fmt_num(c['throughput_gbps'])} | {fmt_num(c['back_to_source_pct'], '%')} | "
            f"{c['failed_ops']}/{c['total_ops']} |"
        )
    lines.append("")
    return "\n".join(lines)


def explain_http_error(action: str, status: int, body: bytes) -> str:
    text = body.decode("utf-8", errors="replace").strip()
    hint = ""
    if "PGRST106" in text or "Invalid schema" in text:
        hint = f" (Hint: expose schema '{DB_SCHEMA}' in Supabase Project Settings -> Data API -> Exposed schemas)"
    return f"{action}: HTTP {status}: {text}{hint}"


def postgrest_upsert(url: str, key: str, table: str, payload: Any) -> None:
    endpoint = f"{url.rstrip('/')}/rest/v1/{table}"
    data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request(
        endpoint,
        data=data,
        method="POST",
        headers={
            "apikey": key,
            "Authorization": f"Bearer {key}",
            "Content-Type": "application/json",
            "Accept-Profile": DB_SCHEMA,
            "Content-Profile": DB_SCHEMA,
            "Prefer": "resolution=merge-duplicates,return=minimal",
        },
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            resp.read()
    except urllib.error.HTTPError as err:
        body = err.read() if err.fp else b""
        raise PublishError(explain_http_error(f"POST /rest/v1/{table}", err.code, body)) from err
    except urllib.error.URLError as err:
        raise PublishError(f"POST /rest/v1/{table} failed: {err.reason}") from err


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Parse dfbench outputs and publish to Supabase schema dfperf.")
    p.add_argument("results_dir", help="Directory containing meta.json and cases/*.json")
    p.add_argument("--out-json", default=None, help="Write combined run+cases JSON to this path")
    p.add_argument("--step-summary", default=None, help="Append Markdown summary to this file (e.g. $GITHUB_STEP_SUMMARY)")
    p.add_argument("--draft", action="store_true", help="Store row with published=false")
    p.add_argument("--dry-run", action="store_true", help="Validate and print summary without contacting Supabase")
    p.add_argument("--skip-remote", action="store_true", help="Skip Supabase upload even when secrets are present")
    return p.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    results_dir = Path(args.results_dir).expanduser().resolve()
    try:
        run_row, case_rows = build_payload(results_dir, published=not args.draft)
    except PublishError as err:
        eprint(f"publish_results: {err}")
        return 1

    if args.out_json:
        out_path = Path(args.out_json)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(
            json.dumps({"run": run_row, "cases": case_rows}, indent=2, ensure_ascii=False) + "\n",
            encoding="utf-8",
        )

    md = render_markdown_summary(run_row, case_rows)
    if args.step_summary:
        with Path(args.step_summary).open("a", encoding="utf-8") as f:
            f.write(md + "\n")

    eprint(
        f"publish_results: run={run_row['id']} status={run_row['status']} "
        f"cases={len(case_rows)} published={run_row['published']}"
    )

    if args.skip_remote or args.dry_run:
        eprint("publish_results: remote upload skipped")
        return 0

    url = (os.environ.get("SUPABASE_URL") or "").strip()
    key = (os.environ.get("SUPABASE_SERVICE_ROLE_KEY") or "").strip()
    if not url or not key:
        eprint("publish_results: SUPABASE_URL or SUPABASE_SERVICE_ROLE_KEY unset; skipping remote upload")
        return 0

    try:
        postgrest_upsert(url, key, "runs", run_row)
        postgrest_upsert(url, key, "cases", case_rows)
    except PublishError as err:
        eprint(f"publish_results: {err}")
        return 1

    eprint(f"publish_results: upserted run {run_row['id']} and {len(case_rows)} cases to schema {DB_SCHEMA}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
