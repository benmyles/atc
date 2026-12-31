"""Reference implementation of Stockroom. Each JSON line is a separate day."""

import json
import sys
from collections import Counter


def process(batch):
    bins = Counter()
    holds = {}
    shipped = Counter()
    seen = set()
    rejected = []

    for event in batch:
        key, action, sku, site, quantity, ref = event
        source = (sku, site)
        reason = None
        if key in seen:
            reason = "duplicate"
        elif action in ("ship", "cancel"):
            if ref not in holds:
                reason = "unknown_hold"
            else:
                item, origin, count = holds.pop(ref)
                if action == "cancel":
                    bins[item, origin] += count
                else:
                    shipped[item] += count
        elif quantity <= 0:
            reason = "quantity"
        elif action == "receive":
            bins[source] += quantity
        elif action == "transfer" and site == ref:
            reason = "same_site"
        elif action not in ("transfer", "hold"):
            reason = "operation"
        elif bins[source] < quantity:
            reason = "shortage"
        elif action == "transfer":
            bins[source] -= quantity
            bins[sku, ref] += quantity
        else:
            bins[source] -= quantity
            holds[key] = (sku, site, quantity)
        seen.add(key)
        if reason:
            rejected.append([key, reason])

    reserved = Counter()
    for sku, site, count in holds.values():
        reserved[sku, site] += count
    rows = [[sku, site, bins[sku, site], reserved[sku, site]]
            for sku, site in sorted(bins.keys() | reserved.keys())
            if bins[sku, site] or reserved[sku, site]]
    return {"stock": rows, "shipped": dict(shipped), "rejected": rejected}


if __name__ == "__main__":
    for line in sys.stdin:
        print(json.dumps(process(json.loads(line)), separators=(",", ":")))
