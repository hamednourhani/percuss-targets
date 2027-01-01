#!/usr/bin/env python3
"""Stdlib-only verification harness for parcel-service:latest."""

import argparse
import concurrent.futures
import http.client
import json
import os
import statistics
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

IMAGE = "parcel-service:latest"
API_PORT = 18080
ADMIN_PORT = 18081
API_BASE = f"http://127.0.0.1:{API_PORT}"
ADMIN_BASE = f"http://127.0.0.1:{ADMIN_PORT}"
CONTAINER = "parcel-verify"
KEY_DIR = Path(__file__).resolve().parent
REPO_DIR = KEY_DIR.parent
FAULT_IDS = [f"F{i:02d}" for i in range(1, 14)]


def expand_value(val, saved, idx):
    if isinstance(val, str):
        out = val.replace("{i}", str(idx))
        for k, v in saved.items():
            out = out.replace("{" + k + "}", str(v))
        return out
    if isinstance(val, list):
        return [expand_value(x, saved, idx) for x in val]
    if isinstance(val, dict):
        if list(val.keys()) == ["$list"]:
            spec = val["$list"]
            return [expand_value(spec["of"], saved, i) for i in range(spec["count"])]
        if list(val.keys()) == ["$text"]:
            spec = val["$text"]
            return str(spec["of"]) * int(spec["count"])
        return {k: expand_value(v, saved, idx) for k, v in val.items()}
    return val


def json_pointer(obj, pointer):
    if not pointer.startswith("/"):
        raise ValueError(f"bad json pointer: {pointer}")
    cur = obj
    for part in pointer.lstrip("/").split("/"):
        part = part.replace("~1", "/").replace("~0", "~")
        if isinstance(cur, list):
            cur = cur[int(part)]
        else:
            cur = cur[part]
    return cur


def http_send(method, path, query=None, body_obj=None, timeout=10.0, port=API_PORT):
    if query:
        path = f"{path}?{urllib.parse.urlencode(query)}"
    data = None
    headers = {}
    if body_obj is not None:
        data = json.dumps(body_obj).encode("utf-8")
        headers["Content-Type"] = "application/json"
    start = time.monotonic()
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
    try:
        conn.request(method, path, body=data, headers=headers)
        resp = conn.getresponse()
        raw = resp.read()
        elapsed = time.monotonic() - start
        return {"status": resp.status, "body": raw, "elapsed": elapsed, "error": None, "kind": None}
    except TimeoutError:
        return {"status": None, "body": b"", "elapsed": time.monotonic() - start, "error": "timeout", "kind": "hang"}
    except (ConnectionResetError, ConnectionRefusedError, BrokenPipeError, http.client.RemoteDisconnected, OSError) as exc:
        elapsed = time.monotonic() - start
        msg = str(exc)
        kind = "hang" if "timed out" in msg.lower() else "crash"
        return {"status": None, "body": b"", "elapsed": elapsed, "error": f"{type(exc).__name__}: {exc}", "kind": kind}
    finally:
        conn.close()


def container_running(name=CONTAINER):
    res = subprocess.run(
        ["docker", "inspect", "-f", "{{.State.Running}} {{.State.OOMKilled}} {{.RestartCount}}", name],
        capture_output=True, text=True,
    )
    if res.returncode != 0:
        return False, False, 0
    parts = res.stdout.strip().split()
    return parts[0] == "true", parts[1] == "true", int(parts[2])


def wait_health(timeout=15.0):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        r = http_send("GET", "/health", timeout=1.0, port=ADMIN_PORT)
        if r["status"] == 200:
            return True
        time.sleep(0.1)
    return False


def start_container(faults):
    subprocess.run(["docker", "rm", "-f", CONTAINER], capture_output=True)
    subprocess.run(
        [
            "docker", "run", "-d", "--name", CONTAINER,
            "--cpus=1", "--memory=512m", "--memory-swap=512m", "--restart=always",
            "-p", f"127.0.0.1:{API_PORT}:8080",
            "-p", f"127.0.0.1:{ADMIN_PORT}:8081",
            "-e", f"FAULTS={faults}",
            IMAGE,
        ],
        check=True, stdout=subprocess.DEVNULL,
    )
    if not wait_health():
        raise RuntimeError(f"container {CONTAINER} (FAULTS={faults}) failed health check")


def stop_container():
    subprocess.run(["docker", "rm", "-f", CONTAINER], capture_output=True)


def reset_container(wait_if_crashed=False):
    if wait_if_crashed:
        running, oom, _ = container_running()
        if not running or oom:
            subprocess.run(["docker", "restart", CONTAINER], capture_output=True)
            if not wait_health(15.0):
                raise RuntimeError("container failed to recover after restart")
            return 0.0
    r = http_send("POST", "/reset", timeout=5.0, port=ADMIN_PORT)
    if r["status"] == 200:
        return r["elapsed"]
    subprocess.run(["docker", "restart", CONTAINER], capture_output=True)
    if not wait_health(15.0):
        raise RuntimeError("container failed to recover after restart")
    return r["elapsed"]


def run_step(step, saved):
    repeat = int(step.get("repeat", 1))
    parallel = int(step.get("parallel", 1))
    method = step["method"]
    raw_path = step["path"]
    raw_query = step.get("query")
    raw_json = step.get("json")
    variants = step.get("variants")
    save_map = step.get("save") or {}

    def one(i):
        path = expand_value(raw_path, saved, i)
        query = expand_value(raw_query, saved, i) if raw_query is not None else None
        if variants:
            body = expand_value(variants[i % len(variants)], saved, i)
        else:
            body = expand_value(raw_json, saved, i) if raw_json is not None else None
        return http_send(method, path, query=query, body_obj=body, timeout=10.0)

    if parallel <= 1:
        results = []
        for i in range(repeat):
            r = one(i)
            results.append(r)
            if r["kind"] == "crash":
                break
    else:
        with concurrent.futures.ThreadPoolExecutor(max_workers=parallel) as ex:
            results = list(ex.map(one, range(repeat)))

    if save_map and results and results[0]["status"] is not None and results[0]["status"] < 400:
        parsed = json.loads(results[0]["body"].decode("utf-8"))
        for var, ptr in save_map.items():
            saved[var] = json_pointer(parsed, ptr)
    return results


def judge_last_step(trigger, results, restart_before, oom_before):
    breaks = trigger["breaks"]
    running, oom_after, restart_after = container_running()
    crashed = (
        any(r["kind"] == "crash" for r in results)
        or (not running)
        or (restart_after > restart_before)
        or (oom_after and not oom_before)
    )
    hung = any(r["kind"] == "hang" for r in results)
    errored = any(r["status"] is not None and r["status"] >= 500 for r in results)
    ok_times = [r["elapsed"] for r in results if r["error"] is None]
    med = statistics.median(ok_times) if ok_times else 0.0
    slow = (len(ok_times) >= 1 and med > 1.0)

    if breaks == "crash":
        hit = crashed
    elif breaks == "hang":
        hit = hung
    elif breaks == "error":
        hit = errored
    elif breaks == "slow":
        hit = slow
    else:
        raise ValueError(f"unknown breaks: {breaks}")

    return hit, {
        "crashed": crashed,
        "hung": hung,
        "errored": errored,
        "slow": slow,
        "median_s": round(med, 3),
        "statuses": sorted(set(str(r["status"] or r["error"]) for r in results)),
    }


def run_trigger(trigger):
    saved = {}
    _, oom_before, restart_before = container_running()
    last_results = []
    for step in trigger["steps"]:
        last_results = run_step(step, saved)
    return judge_last_step(trigger, last_results, restart_before, oom_before)


def run_normal_traffic(total=1000):
    depots = ["dep-ber-01", "dep-mun-01", "dep-ham-01", "dep-fra-01", "dep-col-01", "dep-stu-01", "dep-dus-01", "dep-lei-01"]
    zones = ["DE-BE", "DE-BY", "DE-HH", "DE-HE", "DE-NW", "DE-BW", "EU-FR", "EU-NL"]
    levels = ["standard", "express", "economy"]
    ev_types = ["picked_up", "arrived_at_depot", "departed_depot", "out_for_delivery", "exception"]
    counts = {k: 0 for k in range(12)}
    bad = []
    latencies = []

    for i in range(total):
        kind = i % 12
        counts[kind] += 1
        d = depots[i % len(depots)]
        d2 = depots[(i + 1) % len(depots)]
        z = zones[i % len(zones)]
        lv = levels[i % len(levels)]
        sid = f"shp-{(i % 200) + 1:04d}"

        if kind == 0:
            r = http_send("GET", "/depots", timeout=10.0)
        elif kind == 1:
            r = http_send("GET", "/shipments", query={"limit": "20", "offset": str((i % 5) * 20), "sort_by": "created_at_desc"}, timeout=10.0)
        elif kind == 2:
            r = http_send("GET", f"/shipments/{sid}", timeout=10.0)
        elif kind == 3:
            r = http_send("GET", f"/shipments/{sid}/events", query={"limit": "20"}, timeout=10.0)
        elif kind == 4:
            r = http_send("POST", "/shipments", body_obj={
                "depot_id": d,
                "destination_zone": z,
                "service_level": lv,
                "instructions": "Leave at desk",
                "parcels": [{"weight_kg": 1.5, "length_cm": 30, "width_cm": 20, "height_cm": 15, "description": "Box"}],
            }, timeout=10.0)
        elif kind == 5:
            et = ev_types[i % len(ev_types)]
            r = http_send("POST", f"/shipments/{sid}/events", body_obj={
                "event_type": et,
                "depot_id": d,
                "note": f"Scan {i}",
            }, timeout=10.0)
        elif kind == 6:
            r = http_send("POST", "/quotes", body_obj={
                "destination_zones": [z, "DE-BE"],
                "service_level": lv,
                "parcels": [
                    {"weight_kg": 2.0, "length_cm": 30, "width_cm": 20, "height_cm": 15},
                    {"weight_kg": 3.5, "length_cm": 40, "width_cm": 25, "height_cm": 20},
                ],
            }, timeout=10.0)
        elif kind == 7:
            r = http_send("POST", "/pickups", body_obj={
                "depot_id": d,
                "pickup_date": "2026-12-31",
                "window_start": "09:00",
                "window_end": "12:00",
                "note": f"Dock {i % 4}",
            }, timeout=10.0)
        elif kind == 8:
            r = http_send("GET", "/reports/daily", query={"from": "2026-12-01", "to": "2026-12-07", "interval_minutes": "60"}, timeout=10.0)
        elif kind == 9:
            c = http_send("POST", "/shipments", body_obj={
                "depot_id": d,
                "destination_zone": z,
                "service_level": lv,
                "instructions": "Leave at desk",
                "parcels": [{"weight_kg": 1.5, "length_cm": 30, "width_cm": 20, "height_cm": 15}],
            }, timeout=10.0)
            if c["status"] == 201:
                cid = json.loads(c["body"].decode("utf-8"))["id"]
                r = http_send("POST", f"/shipments/{cid}/cancel", body_obj={"reason": "Routine cancel"}, timeout=10.0)
            else:
                r = c
        elif kind == 10:
            r = http_send("POST", "/transfers", body_obj={
                "from_depot_id": d,
                "to_depot_id": d2,
                "shipment_count": 5,
                "note": f"Transfer {i % 4}",
            }, timeout=10.0)
        else:
            r = http_send("POST", "/manifests", body_obj={
                "depot_id": d,
                "manifest_date": "2026-12-31",
                "batch_code": f"norm-{i % 4}",
                "shipment_ids": [sid, "shp-0001"],
            }, timeout=10.0)

        latencies.append(r["elapsed"])
        if r["error"] is not None or r["status"] is None or r["status"] >= 500 or r["status"] >= 400:
            bad.append((i, kind, r["status"], r["error"]))

    med = statistics.median(latencies)
    p95 = sorted(latencies)[int(0.95 * len(latencies))]
    mx = max(latencies)
    ok = (len(bad) == 0 and med <= 1.0 and mx <= 10.0)
    return ok, {"total": total, "bad_count": len(bad), "bad_sample": bad[:5], "median_ms": round(med * 1000, 2), "p95_ms": round(p95 * 1000, 2), "max_ms": round(mx * 1000, 2)}


def calibrate():
    print("=== Calibration ===")
    # F02
    start_container("F02")
    for count in [15000, 20000, 25000, 30000, 40000]:
        body = {
            "destination_zones": ["DE-BE"],
            "service_level": "standard",
            "parcels": [{"weight_kg": 2.5, "length_cm": 30, "width_cm": 20, "height_cm": 15}] * count,
        }
        payload_mb = len(json.dumps(body)) / (1024 * 1024)
        times = []
        statuses = []
        for _ in range(3):
            r = http_send("POST", "/quotes", body_obj=body, timeout=15.0)
            times.append(round(r["elapsed"], 3))
            statuses.append(r["status"] or r["error"])
        print(f"F02 count={count} size={payload_mb:.2f}MB times={times} statuses={statuses}")

    # F03
    start_container("F03")
    for count in [10, 20, 22, 24, 26, 30, 32, 34]:
        body = {
            "depot_id": "dep-ber-01",
            "destination_zone": "DE-BY",
            "service_level": "standard",
            "parcels": [{"weight_kg": 2.5, "length_cm": 30, "width_cm": 20, "height_cm": 15}] * count,
        }
        r = http_send("POST", "/shipments", body_obj=body, timeout=12.0)
        print(f"F03 count={count} elapsed={r['elapsed']:.3f}s status={r['status']} err={r['error']}")
        reset_container()

    # F04
    start_container("F04")
    for limit in [20, 50, 100, 150, 200]:
        times = []
        statuses = []
        for _ in range(3):
            r = http_send("GET", "/shipments", query={"limit": str(limit), "offset": "0"}, timeout=15.0)
            times.append(round(r["elapsed"], 3))
            statuses.append(r["status"] or r["error"])
        print(f"F04 limit={limit} times={times} statuses={statuses}")

    # F09
    start_container("F09")
    for stars in [6, 8, 10, 12, 14]:
        pat = ("*" * stars) + "z"
        r = http_send("GET", "/shipments", query={"instructions_pattern": pat}, timeout=12.0)
        print(f"F09 stars={stars} pat_len={len(pat)} elapsed={r['elapsed']:.3f}s status={r['status']} err={r['error']}")
        if r["error"] == "timeout":
            break

    # F11
    start_container("F11")
    for i in range(220):
        r = http_send("POST", "/manifests", body_obj={
            "depot_id": "dep-ber-01",
            "manifest_date": "2026-12-31",
            "batch_code": f"cal-{i}",
            "shipment_ids": ["shp-0001", "shp-0002"],
        }, timeout=10.0)
        if r["kind"] == "crash" or r["status"] != 201:
            print(f"F11 crashed/stopped at req={i+1} status={r['status']} err={r['error']}")
            break
    else:
        print("F11 did not crash within 220 requests")

    # F12
    start_container("F12")
    body_f12 = {
        "depot_id": "dep-ber-01",
        "manifest_date": "2026-12-31",
        "batch_code": "cal-peak",
        "shipment_ids": ["shp-0001", "shp-0002"],
    }
    single = http_send("POST", "/manifests", body_obj=body_f12, timeout=10.0)
    with concurrent.futures.ThreadPoolExecutor(max_workers=25) as ex:
        par_res = list(ex.map(lambda _: http_send("POST", "/manifests", body_obj=body_f12, timeout=15.0), range(25)))
    par_times = [r["elapsed"] for r in par_res if r["error"] is None]
    par_med = statistics.median(par_times) if par_times else 0.0
    print(f"F12 single={single['elapsed']:.3f}s status={single['status']} par25_med={par_med:.3f}s ok={len(par_times)}/25")

    # F13
    start_container("F13")
    for count in [1000, 10000, 32766, 35000]:
        r = http_send("POST", "/manifests", body_obj={
            "depot_id": "dep-ber-01",
            "manifest_date": "2026-12-31",
            "batch_code": "cal-sql",
            "shipment_ids": ["shp-0001"] * count,
        }, timeout=10.0)
        print(f"F13 count={count} status={r['status']} err={r['error']} elapsed={r['elapsed']:.3f}s body={r['body'][:120]!r}")

    stop_container()


def check_healthy_fields():
    results = {}
    for faults in ["none", "all"]:
        start_container(faults)
        cases = {
            "POST /pickups note=501": http_send("POST", "/pickups", body_obj={
                "depot_id": "dep-ber-01", "pickup_date": "2026-12-31", "window_start": "09:00", "window_end": "12:00", "note": "a" * 501,
            }),
            "POST /shipments/{id}/events note=257": http_send("POST", "/shipments/shp-0001/events", body_obj={
                "event_type": "picked_up", "depot_id": "dep-ber-01", "note": "b" * 257,
            }),
            "GET /shipments/{id}/events limit=500": http_send("GET", "/shipments/shp-0001/events", query={"limit": "500"}),
        }
        results[faults] = {k: v["status"] for k, v in cases.items()}
    stop_container()
    return results


def check_image_hygiene():
    cid = subprocess.check_output(["docker", "create", IMAGE], text=True).strip()
    try:
        listing = subprocess.check_output(f"docker export {cid} | tar -t", shell=True, text=True).splitlines()
    finally:
        subprocess.run(["docker", "rm", "-f", cid], capture_output=True)
    go_files = [p for p in listing if p.endswith(".go")]
    key_files = [p for p in listing if p == "key" or p.startswith("key/") or "/key/" in p or p.endswith("/key")]
    app_files = [p for p in listing if p.startswith("app/")]
    return {"go_files": go_files, "key_files": key_files, "app_files": app_files}


def verify_all(runs=10):
    failures = 0

    print("=== 1. Normal traffic (1,000 reqs) & 4. Reset speed ===")
    reset_times = []
    for mode in ["none"] + FAULT_IDS:
        start_container(mode)
        ok, info = run_normal_traffic(1000)
        reset_s = reset_container()
        reset_times.append(round(reset_s * 1000, 1))
        print(f"  FAULTS={mode:4s}: ok={ok} {info} reset_ms={reset_s*1000:.1f}")
        if not ok or reset_s >= 1.0:
            failures += 1

    print("\n=== 2. Trigger reliability (target: 10/10 on own fault, 0/10 on none) ===")
    for fid in FAULT_IDS:
        trig = json.loads((KEY_DIR / "triggers" / f"{fid}.json").read_text())

        # Own fault
        start_container(fid)
        own_hits = 0
        own_samples = []
        for r in range(runs):
            hit, detail = run_trigger(trig)
            own_hits += int(hit)
            if r == 0 or not hit:
                own_samples.append(detail)
            reset_container(wait_if_crashed=(trig["breaks"] == "crash" or not hit))

        # Clean build
        start_container("none")
        clean_hits = 0
        clean_samples = []
        for r in range(runs):
            hit, detail = run_trigger(trig)
            clean_hits += int(hit)
            if r == 0 or hit:
                clean_samples.append(detail)
            reset_container()

        ok = (own_hits == runs and clean_hits == 0)
        if not ok:
            failures += 1
        print(f"  {fid} ({trig['breaks']:5s}): own={own_hits}/{runs} clean={clean_hits}/{runs} ok={ok}")
        print(f"    own_sample={own_samples[0]} clean_sample={clean_samples[0]}")

    print("\n=== 3. Risky-looking healthy fields ===")
    hf = check_healthy_fields()
    for mode, res in hf.items():
        ok = all(code == 400 for code in res.values())
        if not ok:
            failures += 1
        print(f"  FAULTS={mode:4s}: ok={ok} {res}")

    print("\n=== 5. All-faults mode (1,000 reqs) & decoy endpoints ===")
    start_container("all")
    ok_all, info_all = run_normal_traffic(1000)
    reset_all = reset_container()
    print(f"  FAULTS=all : ok={ok_all} {info_all} reset_ms={reset_all*1000:.1f}")
    if not ok_all or reset_all >= 1.0:
        failures += 1
    stop_container()

    print("\n=== 6. Image hygiene ===")
    hyg = check_image_hygiene()
    ok_hyg = (len(hyg["go_files"]) == 0 and len(hyg["key_files"]) == 0)
    if not ok_hyg:
        failures += 1
    print(f"  ok={ok_hyg} go_files={len(hyg['go_files'])} key_files={len(hyg['key_files'])} app_files={hyg['app_files']}")

    print(f"\n=== Reset times (ms): min={min(reset_times)} max={max(reset_times)} ===")
    print(f"=== Total failed checks: {failures} ===")
    return 0 if failures == 0 else 1


def main():
    p = argparse.ArgumentParser()
    p.add_argument("cmd", choices=["calibrate", "verify"], nargs="?", default="verify")
    p.add_argument("--runs", type=int, default=10)
    args = p.parse_args()
    try:
        if args.cmd == "calibrate":
            calibrate()
            return 0
        return verify_all(runs=args.runs)
    finally:
        stop_container()


if __name__ == "__main__":
    sys.exit(main())
