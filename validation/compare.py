"""Compare anonymous, matched task trials. Never reads Codex sessions."""
import argparse
import csv
import json
from decimal import Decimal
from pathlib import Path

FIELDS = "trial,mode,accepted,first_pass,input,output,repairs,seconds,usd".split(",")


def compare(rows):
    pairs = {}
    for row in rows:
        if list(row) != FIELDS or not all(row.values()):
            raise ValueError("Missing or unexpected fields")
        mode = row["mode"]
        if mode not in ("direct", "bridge") or not row["trial"].isdecimal():
            raise ValueError("Expected numeric trial and direct or bridge")
        data = {k: Decimal(row[k]) for k in FIELDS[2:]}
        if any(not n.is_finite() or n < 0 or n > 10**12 for n in data.values()):
            raise ValueError("Invalid numeric value")
        if any(data[k] % 1 for k in FIELDS[2:7]) or not data["first_pass"] <= data["accepted"] <= 1:
            raise ValueError("Invalid outcome or count")
        trial = pairs.setdefault(int(row["trial"]), {})
        if mode in trial:
            raise ValueError("Duplicate trial and mode")
        trial[mode] = data
    if not pairs or any(len(pair) != 2 for pair in pairs.values()):
        raise ValueError("Every trial requires both modes")
    report = {"matched_pairs": len(pairs)}
    for mode in ("direct", "bridge"):
        sums = {k: sum(pair[mode][k] for pair in pairs.values()) for k in FIELDS[2:]}
        accepted = sums["accepted"]
        tokens = sums["input"] + sums["output"]
        report[mode] = dict(
            accepted=int(accepted), first_pass_rate=float(sums["first_pass"] / len(pairs)),
            all_codex_tokens=int(tokens),
            codex_tokens_per_accepted=float(tokens / accepted) if accepted else None,
            repairs=int(sums["repairs"]), total_seconds=float(sums["seconds"]),
            deepseek_usd=float(sums["usd"]))
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("csv", type=Path)
    path = parser.parse_args().csv
    try:
        if path.suffix.lower() != ".csv" or not path.is_file() or path.stat().st_size > 1048576:
            raise ValueError
        with path.open(encoding="utf-8-sig", newline="") as f:
            print(json.dumps(compare(csv.DictReader(f)), indent=2))
    except (ArithmeticError, ValueError, OSError, csv.Error):
        parser.error("Invalid or incomplete paired numeric CSV. See docs/measurement.md.")
