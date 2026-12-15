"""Audit a rectangular, one- or two-tool schedule and summarize complete blocks."""
import argparse
import csv
import json
import math
from collections import Counter
from decimal import Decimal
from statistics import median


def require(condition, message):
    if not condition:
        raise ValueError(message)


def seconds(value):
    try:
        duration = float(value)
    except (ValueError, TypeError):
        raise ValueError("invalid duration") from None
    require(math.isfinite(duration) and duration > 0, "expected positive finite seconds")
    return duration


def stats(times):
    if not times:
        return None
    ordered = sorted(times)
    return {"median_s": median(ordered), "p90_s": ordered[math.ceil(0.9 * len(times)) - 1]}


def comparison(tools, savings):
    first, second = tools
    return {
        "wins": {first: sum(x > 0 for x in savings), second: sum(x < 0 for x in savings)},
        "ties": savings.count(0),
        "median_paired_time_saved_s": float(median(savings)),
    }


def summarize(stream, tools, blocks, slots):
    require(len(tools) in (1, 2) and len(set(tools)) == len(tools), "use one or two distinct tools")
    require(blocks > 0 and slots > 0, "invalid schedule dimensions")
    reader = csv.DictReader(stream, strict=True)
    names = reader.fieldnames or []
    required = {"block", "tool", "slot", "scenario", "outcome", "flow_s", "suite_ok"}
    require(required.issubset(names) and len(set(names)) == len(names), "missing or duplicate columns")
    grid = {}
    counts = {t: Counter() for t in tools}
    for r in reader:
        require(None not in r and None not in r.values(), "inconsistent row width")
        tool, outcome = r["tool"], r["outcome"]
        require(tool in counts and r["scenario"].strip(), "unknown tool or empty scenario")
        require(r["block"].isdecimal() and r["slot"].isdecimal(), "invalid block or slot")
        block, slot = int(r["block"]), int(r["slot"])
        require(1 <= block <= blocks and 1 <= slot <= slots, "slot outside plan")
        key = block, tool, slot
        require(key not in grid, "duplicate slot")
        require(outcome in ("pass", "incomplete", "not_run"), "unknown outcome")
        for flag in ("suite_ok", "matched", "http_ok"):
            if flag in r:
                require(r[flag] in ("0", "1"), "invalid flag")
        if outcome == "pass":
            require(r.get("http_ok", "1") == "1", "passed slot lacks service evidence")
            seconds(r["flow_s"])
            # Preserve the CSV decimals so equal block sums compare as ties.
            r["flow_s"] = Decimal(r["flow_s"])
        else:
            require(r["flow_s"] == "" and r["suite_ok"] == "0", "inconsistent incomplete slot")
        if "suite_s" in r and (r["suite_s"] or r["suite_ok"] == "1"):
            r["suite_s"] = seconds(r["suite_s"])
        counts[tool][outcome] += 1
        grid[key] = r

    require(len(grid) == blocks * slots * len(tools), "schedule has missing slots")
    flows, suites = {t: [] for t in tools}, {t: [] for t in tools}
    complete = Counter()
    slot_savings, block_savings = [], []
    eligible = 0
    for b in range(1, blocks + 1):
        group = {t: [grid[b, t, i] for i in range(1, slots + 1)] for t in tools}
        for t, rows in group.items():
            for field in ("suite_ok", "suite_s", "position"):
                require(len({r.get(field) for r in rows}) == 1, "conflicting suite metadata")
            complete[t] += int(rows[0]["suite_ok"])
        if "position" in names:
            require({rows[0]["position"] for rows in group.values()} ==
                    {str(i + 1) for i in range(len(tools))}, "invalid tool order")
        for pair in zip(*group.values()):
            require(len({r["scenario"] for r in pair}) == 1, "mismatched scenarios")
        matched = all(rows[0]["suite_ok"] == "1" for rows in group.values())
        if "matched" in names:
            require(all(r["matched"] == str(int(matched)) for rows in group.values() for r in rows),
                    "matched flag disagrees with complete blocks")
        if not matched:
            continue
        eligible += 1
        for t, rows in group.items():
            flows[t].extend(float(r["flow_s"]) for r in rows)
            if "suite_s" in names:
                suites[t].append(rows[0]["suite_s"])
        if len(tools) == 2:
            savings = [second["flow_s"] - first["flow_s"] for first, second in zip(*group.values())]
            slot_savings.extend(savings)
            block_savings.append(sum(savings))

    report = {"timed_blocks": eligible, "timed_slots_per_tool": eligible * slots, "tools": {}}
    for t, c in counts.items():
        report["tools"][t] = {
            "scheduled": blocks * slots, "started": blocks * slots - c["not_run"],
            "verified": c["pass"], "incomplete": c["incomplete"], "not_run": c["not_run"],
            "complete_suites": complete[t], "flow": stats(flows[t]), "suite": stats(suites[t]),
            "first": stats(flows[t][::slots]),
            "later": stats([x for i, x in enumerate(flows[t]) if i % slots]),
        }
    if eligible and len(tools) == 2:
        first, second = tools
        report.update(comparison(tools, slot_savings))
        report["in_app_block_sums"] = comparison(tools, block_savings)
        report["first_median_time_saved_pct"] = round(
            100 * (1 - median(flows[first]) / median(flows[second])), 4)
    return report


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("csv")
    cli.add_argument("--tools", nargs="+", required=True, help="first tool followed by optional baseline")
    cli.add_argument("--blocks", required=True, type=int)
    cli.add_argument("--slots", required=True, type=int, help="scheduled flows per tool per block")
    args = cli.parse_args()
    try:
        with open(args.csv, encoding="utf-8-sig", newline="") as source:
            result = summarize(source, args.tools, args.blocks, args.slots)
        print(json.dumps(result, indent=2, allow_nan=False))
    except (OSError, ValueError, csv.Error, OverflowError) as error:
        cli.error(str(error))
