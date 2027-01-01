#!/usr/bin/env python3
"""Read the dfbench JSON reports of a CI perf run, emit JSON/Markdown summaries,
and optionally upsert results into Supabase schema `dfperf`.

Standard library only (Python 3.10+).
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.error
import urllib.request
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

DB_SCHEMA = "dfperf"

LATENCY_KEYS = ("min", "avg", "med", "p90", "p95", "p99", "max")


class PublishError(Exception):
    pass


def eprint(*args: Any) -> None:
    print(*args, file=sys.stderr)


def empty_metrics() -> dict[str, Any]:
    metrics: dict[str, Any] = {
        "passed": False,
        "elapsed_sec": None,
        "total_ops": 0,
        "succeeded_ops": 0,
        "failed_ops": 0,
        "failed_pct": 0.0,
        "traffic_total_bytes": None,
        "traffic_back_to_source_bytes": None,
        "traffic_remote_peer_bytes": None,
        "traffic_local_peer_bytes": None,
        "back_to_source_pct": None,
        "throughput_gbps": None,
    }
    for key in LATENCY_KEYS:
        metrics[f"latency_{key}_ms"] = None
    return metrics


def parse_dfbench_json(doc: dict[str, Any]) -> dict[str, Any]:
    """Map the report written by `dfbench file-bench|dfget-bench --report-json` to case columns.

    Metrics that were not measured are None rather than zero, so they do not drag down the trends:
    the latency and throughput when no download succeeded, and the traffic when the metrics of
    some peers could not be read.
    """
    metrics = empty_metrics()
    total = int(doc.get("total") or 0)
    succeeded = int(doc.get("succeeded") or 0)
    failed = int(doc.get("failed") or 0)
    elapsed = doc.get("elapsed_seconds")
    elapsed = float(elapsed) if elapsed is not None else None

    metrics.update(
        {
            "passed": doc.get("passed") is True,
            "elapsed_sec": round(elapsed, 3) if elapsed is not None else None,
            "total_ops": total,
            "succeeded_ops": succeeded,
            "failed_ops": failed,
            "failed_pct": round(failed * 100.0 / total, 2) if total else 0.0,
        }
    )

    latency = doc.get("latency_ms")
    if succeeded > 0 and isinstance(latency, dict):
        for key in LATENCY_KEYS:
            value = latency.get(key)
            metrics[f"latency_{key}_ms"] = round(float(value), 3) if value is not None else None

    traffic = doc.get("traffic_bytes")
    sampled = int(doc.get("sampled") or 0)
    members = int(doc.get("members") or 0)
    if isinstance(traffic, dict) and members > 0 and sampled == members:
        total_bytes = int(traffic.get("total") or 0)
        back_to_source = int(traffic.get("back_to_source") or 0)
        metrics.update(
            {
                "traffic_total_bytes": total_bytes,
                "traffic_back_to_source_bytes": back_to_source,
                "traffic_remote_peer_bytes": int(traffic.get("remote_peer") or 0),
                "traffic_local_peer_bytes": int(traffic.get("local_peer") or 0),
            }
        )
        if total_bytes > 0:
            metrics["back_to_source_pct"] = round(back_to_source * 100.0 / total_bytes, 2)
        if succeeded > 0 and elapsed:
            metrics["throughput_gbps"] = round(total_bytes * 8.0 / 1e9 / elapsed, 4)

    return metrics


def read_case_file(results_dir: Path, rel: Any) -> Path | None:
    if not rel:
        return None
    path = Path(rel)
    if not path.is_absolute():
        path = results_dir / path
    return path if path.is_file() else None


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
        report_path = read_case_file(results_dir, desc.get("report_file"))
        raw_report = report_path.read_text(encoding="utf-8", errors="replace") if report_path else ""

        exit_code = int(desc.get("exit_code", 1))
        json_path = read_case_file(results_dir, desc.get("report_json_file"))
        parsed: dict[str, Any] | None = None
        if json_path:
            try:
                parsed = parse_dfbench_json(json.loads(json_path.read_text(encoding="utf-8")))
            except (ValueError, TypeError, AttributeError) as err:
                eprint(f"publish_results: invalid dfbench JSON report {json_path}: {err}")
        if parsed is None:
            # dfbench writes no JSON report when it fails before the downloads finish.
            eprint(f"publish_results: no usable dfbench JSON report for {desc['case_key']}, recording it as failed")
            parsed = empty_metrics()
        status = "PASS" if parsed["passed"] and exit_code == 0 else "FAIL"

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
    p = argparse.ArgumentParser(description="Read dfbench JSON reports and publish to Supabase schema dfperf.")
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
