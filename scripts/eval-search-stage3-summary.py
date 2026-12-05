#!/usr/bin/env python3
"""Summarize a completed isolated k6 window and its resource samples."""
import argparse
import json
import re
from pathlib import Path


SIZE_IN_MIB = {"B": 1 / 2**20, "KiB": 1 / 2**10, "MiB": 1, "GiB": 2**10}
CPU_IDLE = re.compile(r"([\d.]+)% idle")
COUNTER_TAG = re.compile(r"stage3_query_samples\{query_id:(q\d+)\}")


def counters(path: Path) -> dict[str, int]:
    values = {}
    for line in path.read_text().splitlines()[1:]:
        if line.startswith("container "):
            break
        key, value = line.split()
        values[key] = int(value)
    return values


def pool_state(path: Path) -> dict:
    return json.loads(path.read_text().rstrip().splitlines()[-1])


def resources(path: Path) -> dict:
    external_cpu, idle_cpu, postgres_cpu, postgres_memory = [], [], [], []
    external = 0.0
    for line in path.read_text().splitlines():
        if re.match(r"\d{4}-\d{2}-\d{2}T", line):
            external = 0.0
        elif match := CPU_IDLE.search(line):
            idle_cpu.append(float(match[1]))
            external_cpu.append(external)
        elif line.count("\t") == 2:
            name, cpu, mem = line.split("\t")
            if re.search(r"devicepilot-stage3-\d+-.+", name):
                if name.endswith("-postgres-1"):
                    postgres_cpu.append(float(cpu.removesuffix("%")))
                    match = re.match(r"([\d.]+)([KMG]iB|B)", mem)
                    if match:
                        postgres_memory.append(float(match[1]) * SIZE_IN_MIB[match[2]])
            else:
                external += float(cpu.removesuffix("%"))
    return {
        "hostCPUIdlePercent": idle_cpu,
        "externalCPUPercent": external_cpu,
        "postgresCPUPercent": postgres_cpu,
        "postgresMemoryPeakMiB": max(postgres_memory, default=None),
    }


def consecutive(values: list[float], count: int, predicate) -> bool:
    return any(all(predicate(x) for x in values[i:i + count]) for i in range(len(values) - count + 1))


def summarize(path: Path) -> dict:
    metadata = dict(line.split("=", 1) for line in (path / "window.txt").read_text().splitlines())
    metrics = json.loads((path / "summary.json").read_text())["metrics"]
    before, after = counters(path / "before.txt"), counters(path / "after.txt")
    pool_before, pool_after = pool_state(path / "before.txt"), pool_state(path / "after.txt")
    samples = {
        match[1]: int(value["count"])
        for name, value in metrics.items() if (match := COUNTER_TAG.fullmatch(name))
    }
    request_count = int(metrics["http_reqs"]["count"])
    http_errors = metrics["http_req_failed"]["passes"]
    check_failures = metrics["checks"]["fails"]
    perf = metrics["http_req_duration"]
    resources_sampled = resources(path / "resources.txt")
    reasons = []
    if int((path / "exit-code.txt").read_text()) or http_errors or check_failures:
        reasons.append("request_or_check_failure")
    if request_count < int(metadata["minimum"]) or len(samples) != 48 or min(samples.values(), default=0) == 0:
        reasons.append("insufficient_query_samples")
    if request_count != sum(samples.values()) or request_count != int(metrics["iterations"]["count"]):
        reasons.append("inconsistent_request_iteration_or_query_counts")
    if len(resources_sampled["hostCPUIdlePercent"]) < 3 or resources_sampled["postgresMemoryPeakMiB"] is None:
        reasons.append("resource_samples_missing")
    if consecutive(resources_sampled["externalCPUPercent"], 2, lambda x: x > 10):
        reasons.append("external_container_interference")
    if consecutive(resources_sampled["hostCPUIdlePercent"], 3, lambda x: x < 10):
        reasons.append("host_cpu_interference")
    return {
        **metadata,
        "valid": not reasons,
        "invalidReasons": reasons,
        "requests": request_count,
        "rps": metrics["http_reqs"]["rate"],
        "p50Ms": perf["med"],
        "p95Ms": perf["p(95)"],
        "p99Ms": perf["p(99)"],
        "httpErrors": http_errors,
        "checkFailures": check_failures,
        "queryCounts": samples,
        "poolWaitCount": pool_after["emptyAcquireCount"] - pool_before["emptyAcquireCount"],
        "poolWaitNanoseconds": pool_after["emptyAcquireNanoseconds"] - pool_before["emptyAcquireNanoseconds"],
        "postgresCPUUsec": after["usage_usec"] - before["usage_usec"],
        "postgresThrottledUsec": after["throttled_usec"] - before["throttled_usec"],
        "postgresCPUPeriods": after["nr_periods"] - before["nr_periods"],
        "postgresThrottledPeriods": after["nr_throttled"] - before["nr_throttled"],
        **resources_sampled,
    }


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("windows", nargs="+", type=Path)
    args = parser.parse_args()
    for window in args.windows:
        print(json.dumps({"window": window.name, **summarize(window)}, sort_keys=True))


if __name__ == "__main__":
    main()
