# MFTracer for TRON

MFTracer follows USDT transfers from a set of TRON addresses. Start at a
sender to see where the funds went, or start at a recipient and use
`-reverse` to trace them back. Both directions use the same local transfer
graph. You can build one from a CSV file without running a TRON node.

## Trace two transfers

In the [example](examples/transfers.csv), A sends 20,000 USDT to B. In the
next block partition, B sends 5,000 USDT to C. Run the following commands
from a fresh copy of `mftracer/` with Go 1.24 or later.

```sh
go build -o mftracer .
cp config.example.toml config.toml
./mftracer build -input examples/transfers.csv

./mftracer -start 7 -end 9 -source examples/source.csv -out results/downstream
./mftracer -start 7 -end 9 -source examples/target.csv -reverse -out results/upstream
```

Starting at A, the tracer follows both payments. The first data row of
`results/downstream.alln.csv` shows B with 15,000 USDT remaining.

Starting at C changes how much of the first payment we can trace back to
A. In `results/upstream.alle.csv`, the row for A to B still shows 20,000
under `value`. Its `used_value` is 5,000 because that's all C received.

You can also run `go test ./...` in this directory. The [end-to-end tests](experiment/trace_test.go)
check the reports against both a graph built from the example CSV and a
small fixture encoded by the original graph writer.

## Use your own transfers

Follow the [CSV import guide](BUILD.md) to build a graph. Filter your input
to TRON USDT first. The builder treats every row as USDT. Within a block,
it uses the CSV row order unless you supply an explicit `index` column.
It won't overwrite an existing database.

The builder prints the partition range to pass to the tracer. Each
partition covers a million blocks. For example, `-start 7 -end 9` reads
partitions 7 and 8, covering blocks 7,000,000 through 8,999,999. All
partitions in the range must exist.

Put one TRON Base58Check address per line in each address file, as in
[source.csv](examples/source.csv). The `address` header is optional.
Use a different `-out` prefix for each run to keep earlier reports.

| Option | When to use it |
| --- | --- |
| `-source FILE` | Supply the starting addresses in either direction (required). |
| `-out PREFIX` | Choose the path prefix for all reports (required). |
| `-reverse` | Follow incoming transfers from newest to oldest. |
| `-allowed FILE` | Exempt addresses from the degree limit. Include the seeds here if you want to exempt them too. |
| `-forbidden FILE` | Stop expanding these addresses. Funds can still reach them. This takes priority over `-allowed`. |
| `-destination FILE` | Narrow the search to paths to these targets before allocating funds. |

**Choosing targets can change the amounts in the trace.** Suppose B sent
18,000 USDT to D before paying C in the example above. In a downstream
trace from A, only 2,000 of the original 20,000 would be left to follow
to C. With C as the sole target, the search drops the payment to D, so
the tracer attributes the full 5,000 to C. To see C's share of the full
trace, omit `-destination` and filter the reports afterward.

To stop at a target, include it in both `-destination` and `-forbidden`.
The tracer removes seeds from both lists. If no targets remain, it skips
target pruning.

## Read the reports

The files share the prefix you pass to `-out`. Amounts are in USDT, rounded
to two decimal places.

- `.alle.csv` lists transfers with a positive traced amount in processing
  order. It keeps the on-chain sender and recipient. Upstream runs also
  write `.alle.reversed.csv` with the endpoints swapped.
- `.alln.csv` lists every address reached, including seeds, in descending
  order of `remaining`. The first 100 rows also appear in `.topn.csv`.
- `.stop.csv` lists targets reached during the trace. `.unknown.csv` lists
  addresses with more than 10,000 USDT remaining, excluding seeds and targets.

`remaining` is `total_in - total_out` in the direction of the trace. It
describes the funds tracked in this run. A seed can start a new flow, so
its remaining amount can be negative even when its on-chain balance is
positive.

## How the tracer selects transfers

The [search](search/maingraph.go) first uses the earliest and latest block
for each address pair to select candidate edges. The [flow calculation](flow/graph.go)
then processes individual transfers in order, carrying balances across
partitions. Set the limits for each stage in `config.toml`. The values
below come from the [sample configuration](config.example.toml).

- `search.depth` limits the search to 10 hops (valid range 1–255). With
  `search.out_degree_limit = 100`, the search stops expanding an address
  if it has more than 100 distinct neighbors in the search direction
  within a partition.
- `flow.activate_threshold` sets the minimum amount to start or forward a
  flow (100 USDT). Lower it for smaller payments.
- `flow.age_limit` is 10 hops (valid range 1–63). When paths merge, the
  balance can move on if at least one path is below the limit. All hop
  counts then advance together. The `age_list` column shows these counts
  separated by `|`, and `age` encodes them as a bitmap.

For a narrower window, set `RQ2_TRACE_MIN_POS` (inclusive) or
`RQ2_TRACE_MAX_POS` (exclusive) to a decimal position, computed as
`(block_height << 16) | index`. These bounds apply after graph search.

The command calls [`TraceDownstreamLight`](experiment/trace.go) in both
directions. This routine leaves source labeling off, so `flow.label_limit`
has no effect and the reports show `label_len` as zero and `label` as empty.

## Storage

Set `database.path` to the parent of the Pebble `db/` directory. For
example, the sample configuration opens `data/graph/db/` read-only during
tracing. The search loads the requested partition indexes together and
writes the selected address pairs to a temporary directory under
`database.cache`. The tracer reads the transfers one partition at a time
and removes the temporary directory when it finishes.

If you're working with an existing graph, the [reader](graph/graph.go)
uses `G` keys for partition indexes and `S` keys for transfers between
each pair of local address IDs. See the [encoder](graph/encode.go) and
[decoder](graph/decode.go) for the record layout. Older graphs can have
multiple transfers at the same position. Their relative order is unspecified.

One detail matters when comparing upstream traces with the original code.
This version keeps each partition paired with its own address index during
[target pruning](search/maingraph_test.go). The original implementation
could lose paths when an address had different IDs in different partitions.
