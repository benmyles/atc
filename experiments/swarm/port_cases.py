#!/usr/bin/env python3
"""Generate evaluator-only Stockroom input or check candidate output offline."""

import argparse
import json
from pathlib import Path
import random
from port.reference import process


def cases(seed):
    yield []
    yield [["a", "receive", "s", "a", 3_000_000_000, ""],
           ["b", "hold", "s", "a", 5, ""], ["c", "cancel", "", "", 0, "b"],
           ["d", "ship", "", "", 0, "b"], ["d", "hold", "s", "a", 0, ""]]
    yield [[str(i), "receive", "sku", "east", 1, ""] for i in range(3000)]
    rng = random.Random(seed)
    sites = ["east", "west", "north"]
    for _ in range(80):
        batch = []
        holds = []
        for n in range(rng.randint(15, 220)):
            key = str(n if rng.random() < .9 else rng.randrange(n + 1))
            op = rng.choice("receive receive hold hold transfer ship cancel other".split())
            ref = rng.choice(sites) if op == "transfer" else (
                rng.choice(holds) if holds and rng.random() < .8 else "missing")
            if op == "hold":
                holds.append(key)
            qty = rng.randint(5, 40) if op == "receive" else rng.randint(-2, 9)
            batch.append([key, op, rng.choice("abc"), rng.choice(sites), qty, ref])
        yield batch


def no_duplicates(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("duplicate field")
    return result


def verify(seed, output):
    lines = iter(output)
    for n, batch in enumerate(cases(seed), 1):
        actual = json.loads(next(lines, ""), object_pairs_hook=no_duplicates)
        if json.dumps(actual, sort_keys=True) != json.dumps(process(batch), sort_keys=True):
            raise ValueError(f"Incorrect Stockroom result on batch {n}")
    if next(lines, None) is not None:
        raise ValueError("Extra output")
    return n


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--seed", required=True, type=int)
    cli.add_argument("--check", type=Path)
    args = cli.parse_args()
    if args.check:
        with args.check.open() as stream:
            print(f"PASS  {verify(args.seed, stream)} Stockroom batches")
    else:
        for day in cases(args.seed):
            print(json.dumps(day, separators=(",", ":")))
