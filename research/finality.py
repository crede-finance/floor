"""Compare funding windows against sampled height crossings, without an RPC."""

import argparse
import csv
import json
from datetime import datetime


def replay(rows, windows, budget):
    """Count completions with strictly more than the quote budget remaining.

    Neither a sampled height nor a time fit establishes a canonical request,
    an executable quote, or successful funding. Keep gaps and open waits out
    of the denominator and report them separately.
    """
    pending = {}
    waits = []
    fit = dict.fromkeys(windows, 0)
    dropped = errors = gaps = 0
    gap_seconds = unfinished = 0
    previous = highest = funding_clock = None
    gap_start = None

    def oldest_wait():
        return max((funding_clock - start for start, _ in pending.values()), default=0)

    for row in rows:
        # A gap ends the observed waits even if no valid sample follows.
        # Only a later valid pair can establish its duration.
        if row.get("gap_detected") == "true" and previous is not None and gap_start is None:
            gap_start = previous
            gaps += 1
            unfinished = max(unfinished, oldest_wait())
            dropped += len(pending)
            pending.clear()
        if row["status"] != "ok":
            errors += 1
            continue
        sampled = datetime.fromisoformat(row["sampled_at"]).timestamp()
        height, stamp = int(row["latest_block"]), int(row["latest_time"])
        finalized = int(row["finalized_block"])
        final_hash = row.get("finalized_hash")
        head_hash = row.get("latest_hash")
        final_time = int(row["finalized_time"]) if row.get("finalized_time") else None
        if previous is not None and sampled < previous:
            raise ValueError("samples must be in time order")
        # Older samplers could report contradictory heads as a successful pair.
        older_head = height < finalized or (final_time is not None and stamp < final_time)
        hash_conflict = head_hash and final_hash and head_hash != final_hash
        time_conflict = final_time is not None and stamp != final_time
        if older_head or (height == finalized and (hash_conflict or time_conflict)):
            errors += 1
            continue
        if gap_start is not None:
            gap_seconds += sampled - gap_start
            gap_start = None
        previous = sampled
        funding_clock = max(sampled, stamp)
        completed = []
        for number in list(pending):
            if number <= finalized:
                start, block_hash = pending.pop(number)
                if number == finalized and final_hash and block_hash and final_hash != block_hash:
                    dropped += 1
                else:
                    completed.append(start)
        if height > finalized:
            pending[height] = stamp, head_hash
        elif highest is not None and height > highest and head_hash == final_hash:
            completed.append(stamp)
        highest = max(height, highest or 0)
        for start in completed:
            waits.append(sampled - start)
            for seconds in fit:
                if funding_clock - start + budget < seconds:
                    fit[seconds] += 1

    if previous is None:
        raise ValueError("no successful samples")
    return {
        "failed_samples": errors,
        "gaps": gaps,
        "gap_seconds": round(gap_seconds, 6),
        "dropped_heights": dropped,
        "unfinished_heights": len(pending),
        "longest_unfinished_seconds": round(max(unfinished, oldest_wait()), 6),
        "completed_heights": len(waits),
        "max_wait_seconds": round(max(waits), 6) if waits else None,
        "execution_budget_seconds": budget,
        "fit_by_timeout_seconds": fit,
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("csv")
    parser.add_argument("--windows", type=int, nargs="+", default=[120, 1020, 1200, 1800, 3600])
    parser.add_argument("--budget", type=int, default=67, help="execution budget in seconds")
    args = parser.parse_args()
    if args.budget < 0 or min(args.windows) <= 0:
        parser.error("windows must be positive and budget nonnegative")
    with open(args.csv, newline="", encoding="utf-8") as source:
        print(json.dumps(replay(csv.DictReader(source), args.windows, args.budget), indent=2))
