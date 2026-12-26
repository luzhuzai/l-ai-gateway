"""Recount G16 smoke evidence without the Go generator or a running database."""
import json
import sys
from collections import Counter
from pathlib import Path


def require(ok, message):
    if not ok:
        raise ValueError(message)


def check_matrix(data):
    paths = ("h2", "quic-go", "lquic")
    rounds, tenants = data["Rounds"], data["Tenants"]
    require(type(rounds) is int and 1 <= rounds <= 100 and
            type(tenants) is int and 1 <= tenants <= 64, "invalid matrix")
    require(data["Path"] == "all" or data["Path"] in paths, "unknown path")
    if data["Path"] != "all":
        paths = (data["Path"],)
    if data["ContentionProbe"]:
        require(data["Scope"] == "app_pg_smoke" and tenants > 1, "missing contrast")
    groups = (1, tenants) if tenants > 1 else (1,)
    expected = Counter((i, n, p) for i in range(1, rounds + 1) for n in groups for p in paths)
    actual = Counter((s["Round"], s["Tenants"], s["Path"]) for s in data["Stages"])
    require(expected == actual, "missing or duplicate stage")


def check_waits(stage, probe):
    w, g = stage["Waits"], stage["Gateway"]
    for key in ("PoolAcquires", "PoolEmptyAcquires", "PoolCancelled", "PoolAcquireTime",
                "PoolEmptyWait", "PGSamples", "BlockedSamples", "PeakBlocked", "OldestObservedWait"):
        require(type(w[key]) is int and w[key] >= 0, "invalid Waits")
    require(w["BlockedSamples"] <= w["PGSamples"] and w["PoolEmptyAcquires"] <= w["PoolAcquires"]
            and w["ProbeReleased"] is probe and g["Queued"] >= 0 and g["Wait"] >= 0, "inconsistent waits")
    if probe:
        require(w["PGSamples"] > 0, "missing PG samples")
        if stage["Tenants"] == 1:
            require(min(w["BlockedSamples"], w["PeakBlocked"], w["PoolEmptyWait"],
                        w["PoolEmptyAcquires"], g["Queued"], g["Wait"]) > 0, "probe")


def check_dist(dist, values):
    values.sort()
    n = len(values)
    require(dist["Count"] == n and dist["Max"] == (values[-1] if n else 0), "latency population")
    require(("P99" in dist) == (n >= 10000), "P99 sample threshold")
    for percentile in (50, 95, 99):
        if percentile == 99 and n < 10000:
            continue
        require(dist[f"P{percentile}"] == (values[(n * percentile - 1)//100] if n else 0), "quantile")


def check(path):
    data = json.load(sys.stdin) if str(path) == "-" else json.loads(path.read_bytes())
    require(data["Format"] == "G16-v3" and data["Capacity"] == "not_evaluated", "unexpected format or claim")
    p = data["Plan"]
    fixture = p["Scenario"]
    require(p["Rate"] > 0 and p["Requests"] > 0 and p["Warmup"] >= 0, "invalid plan")
    require(data["Scope"] in ("transport_smoke", "app_pg_smoke"), "unknown scope")
    check_matrix(data)
    attempts = settled = pending = 0
    for stage in data["Stages"]:
        protocol = "h2" if stage["Path"] == "h2" else "h3"
        gateway = stage["Gateway"]
        require(gateway["ALPN"] == protocol and gateway["Active"] == gateway["BadProtocol"] == 0, "entrance")
        rows = stage["Rows"]
        require(len(rows) == p["Warmup"] + p["Requests"], "plan size")
        for i, row in enumerate(rows):
            require(row["Planned"] == i * 10**9 // p["Rate"] and row["Tenant"] == i % stage["Tenants"], "schedule")
            if row["Outcome"] == "missed":
                require(not any(k in row for k in ("Started", "TransportWritten", "GatewayArrival")), "missed send")
                continue
            require(row["ClientCancelled"] is row["CancelPlanned"], "client cancellation")
            require(row["Outcome"] == ("cancelled" if row["CancelPlanned"] else "completed"), "outcome")
            require(row["Status"] == 200 and row["Protocol"] == protocol and not row.get("Fallback"), "protocol")
            require(row["Events"] == (1 if row["CancelPlanned"] else fixture["Events"]), "event count")
            require(row["ScheduledTTFT"] == row["Started"] - row["Planned"] + row["TTFT"], "schedule delay")
            require(row["Planned"] <= row["Started"] < len(rows) * 10**9 // p["Rate"], "launch time")
            require(row["Elapsed"] >= row["TTFT"] >= fixture["First"], "TTFT")
            # Gateway offsets are relative to the earlier start barrier.
            require(row["GatewayArrival"] >= row["Started"], "gateway window")
            if protocol == "h2":
                require(row["TransportWritten"] >= row["Started"], "transport window")
            else:
                require("TransportWritten" not in row, "unsupported H3 write timestamp")
        for key, group in [("Steady", rows[p["Warmup"]:]), ("Warmup", rows[:p["Warmup"]])]:
            if not group:
                continue
            s = stage[key]
            counts = Counter(row["Outcome"] for row in group)
            begin = group[0]["Planned"]
            end = (p["Warmup"] if key == "Warmup" else len(rows)) * 10**9 // p["Rate"]
            calls = [r for r in group if r["Outcome"] != "missed"]
            proof = "TransportWritten" if protocol == "h2" else "GatewayArrival"
            sent = sum(begin <= r["Started"] < end and begin <= r[proof] < end for r in calls)
            arrived = sum(begin <= r["GatewayArrival"] < end for r in calls)
            require(s["Planned"] == len(group) and s["Launched"] == len(calls)
                    and s["Missed"] == counts["missed"], "denominator")
            require(s["Sent"] == sent and s["Late"] == len(calls) - sent
                    and s["ArrivalsInWindow"] == arrived and s["Unconfirmed"] == 0, "window counts")
            require(sent * 100 >= len(group) * 99 and s["LoadValid"] is True
                    and not s.get("InvalidReason"), "underdrive in send window")
            require(type(s["Accepted"]) is int and s["Accepted"] == sum(r["Status"] == 200 for r in calls), "Accepted")
            require(type(s["NoContent"]) is int and s["NoContent"] == sum(r.get("TTFT") is None for r in calls), "NoContent")
            require(s["OutstandingAtEnd"] == sum(
                r["Started"] < end < r["Started"] + r["Elapsed"]
                for r in rows if r["Outcome"] != "missed"), "outstanding calls")
            quota = len(group)*p["CancelPercent"]//100
            require(counts["completed"] == s["Completed"] and counts["cancelled"] == s["Cancelled"]
                    == s["CancelPlanned"] == sum(r["CancelPlanned"] for r in group) == quota, "cancellation quota")
            require(s["Rejected"] == s["Failed"] == s["Timeout"] == s["Fallback"] == 0, "failures")
            for field in ("TTFT", "ScheduledTTFT", "MaxGap"):
                check_dist(s[field], [r[field] for r in group if r["Outcome"] == "completed"])
            check_dist(s["LaunchLag"], [r["Started"] - r["Planned"] for r in calls])
        require(not stage.get("Issues") and not stage.get("AuditFailed"), "invalid stage")
        u = stage["Upstream"]
        actual = [row for row in rows if row["Outcome"] != "missed"]
        require(gateway["Arrivals"] == u["Physical"] == len(actual), "physical calls")
        numbers = range(attempts+1, attempts+len(actual)+1)
        require(set(u["Outcomes"]) == {str(i) for i in numbers}, "provider sequence")
        terminals = Counter(u["Outcomes"].values())
        require(u["Other"] == 0 and u["Complete"] == terminals["complete"] and
                u["Cancelled"] == terminals["cancelled"] and u["Complete"] + u["Cancelled"] == len(actual),
                "provider outcomes")
        client_cancelled = sum(row["ClientCancelled"] for row in actual)
        require(client_cancelled == stage["ClientCancellations"] == u["Cancelled"]
                and stage["CancellationMisses"] == 0, "cancellation propagation")
        attempts += len(actual)
        if data["Scope"] == "app_pg_smoke":
            check_waits(stage, data["ContentionProbe"])
            require(stage["MatchedAttempts"] == len(actual), "unmatched attempts")
            require(sorted(r["PhysicalNumber"] for r in actual) == list(numbers), "physical sequence")
            require(stage["Signals"].get("cancel_to_upstream_return", {}).get("Count", 0) == u["Cancelled"], "missing cancellation samples")
            cost = 2000 + 8000 * fixture["Events"]
            cancel_settled = cancel_pending = cancel_charged = 0
            for row in actual:
                terminal = u["Outcomes"][str(row["PhysicalNumber"])]
                require(row["UpstreamOutcome"] == terminal and
                        (terminal == "cancelled") == row["ClientCancelled"], "physical cancellation")
                bill = row["Attempt"]
                require(bill["ReservedNanos"] == cost, "per-attempt reservation")
                if bill["BillingStatus"] == "SETTLED":
                    require(bill["Status"] in ("SUCCEEDED", "CANCELLED") and
                            bill["ChargedNanos"] == cost, "invalid settlement")
                    settled += 1
                    if row["ClientCancelled"]:
                        cancel_settled += 1
                        cancel_charged += bill["ChargedNanos"]
                else:
                    require(bill["BillingStatus"] == "PENDING" and bill["Status"] == "CANCELLED"
                            and bill["ChargedNanos"] == 0, "invalid pending")
                    pending += 1
                    cancel_pending += row["ClientCancelled"]
            require(stage["CancelledSettled"] == cancel_settled and stage["CancelledPending"] == cancel_pending
                    and stage["CancelledChargedNanos"] == cancel_charged, "cancelled billing")
            a = stage["LedgerCumulative"]
            require(a["Attempts"] == a["Requests"] == attempts and a["Outbox"] == attempts*2 and a["Postings"] == attempts*4, "ledger counts")
            require(type(a["Reserved"]) is int and a["Reserved"] == attempts * cost, "Reserved")
            require(a["Settled"] == settled and a["ChargedNanos"] == settled*cost, "settlements")
            require(a["Pending"] == pending and a["PendingNanos"] == pending*cost and a["Held"] == 0, "pending")
            require(a["ReconciliationChecked"] is True and a["ReconcileDifferences"] == [0]*4, "reconciliation")
    print(f"{path.name} — {len(data['Stages'])} smoke stages verified")


if __name__ == "__main__":
    if len(sys.argv) == 1:
        sys.exit("provide at least one G16 smoke JSON file")
    for name in sys.argv[1:]:
        try:
            check(Path(name))
        except (ValueError, OSError, KeyError, TypeError, IndexError, ArithmeticError) as exc:
            sys.exit(f"{name} — {exc}")
