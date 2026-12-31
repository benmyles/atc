# Port Stockroom from Python to Go

Implement the behavior of [reference.py](reference.py) in a Go command at `./cmd/stockroom`. Use the standard library only. Add a `go.mod`, focused tests and a brief explanation of your design. Keep this prompt and the reference unchanged. The binary must run on its own without Python, a subprocess, network access or extra files.

Read one valid JSON array per line and emit one JSON object per line. Each array represents an independent day with empty initial stock. Each event has six fields in order, `[id, action, sku, site, quantity, ref]`. Strings are ASCII identifiers or empty strings. Quantities are integers. Use 64-bit totals. A day may exceed the default Go scanner limit.

- Process events in input order. Remember every ID, including rejected events. Return duplicate rejections without applying the event again.
- Receipts add available stock. Transfers move it to the site in `ref`. Holds reserve it using the event ID. Ship or cancel a hold once, by reference. A shipment consumes reserved units. A cancellation returns them to their original site.
- Reproduce the reference's error precedence and ordering. Omit rows with neither available nor reserved stock. Sort rows by SKU, then site. Return empty lists and maps with the same JSON types as the reference.

## Example input

```json
[["a","receive","x","east",9,""],["b","hold","x","east",4,""],["c","transfer","x","east",6,"west"]]
```

## Expected output

```json
{"stock":[["x","east",5,4]],"shipped":{},"rejected":[["c","shortage"]]}
```

The evaluator runs `go test -count=1 ./...` and `go build -o /out/stockroom ./cmd/stockroom`. It compares the compiled binary with the reference on held-out batches and checks that a failed event has no unintended effects. Work offline. Supply a single reviewable result.
