# MFTracer

MFTracer traces USDT transfers on TRON from a set of seed addresses. It supports downstream tracing in transaction order and upstream tracing in reverse order. This release contains the [`experiment.TraceDownstreamLight`](experiment/trace.go) pipeline used in the guarantee platform study.

## Build and test

Use Go 1.24 or later. Run these commands from the project root.

```sh
go build -o mftracer .
go test ./...
```

The [end-to-end tests](experiment/trace_test.go) check the same downstream and upstream CSV reports against two temporary databases. One uses records from the original graph writer. The other is built directly from the [example transfers](examples/transfers.csv). No external dataset is required.

## Try the CSV builder

Follow [Building a graph from CSV](BUILD.md) for the input format and a complete example. With a fresh checkout, these commands build the sample database and trace its two transfers.

```sh
cp config.example.toml config.toml
./mftracer build -input examples/transfers.csv
./mftracer -start 7 -end 9 -source examples/source.csv -out results/downstream
```

## Run on a graph dataset

Build a TRON USDT graph with `mftracer build` or supply an existing graph in the [storage format](#storage-format) below. The study dataset, real address lists and data collection are outside this release.

1. Copy `config.example.toml` to `config.toml` in the working directory.
2. Set `database.path` to the **parent** of the Pebble `db/` directory. For example, `path = "data/graph"` opens `data/graph/db/` read-only. Set `database.cache` to a writable directory with space for the selected edges. Each run creates and cleans up its own subdirectory.
3. Prepare one-column address files with one TRON Base58Check address per line. An `address` header and blank lines are optional.

The examples trace partition 68, which covers block heights 68,000,000 through 68,999,999. The range `[start, end)` uses **partition IDs**, each covering one million blocks. Every requested partition must be present.

```sh
./mftracer -start 68 -end 69 -source data/seeds.csv \
  -allowed data/seeds.csv -out results/downstream

./mftracer -start 68 -end 69 -source data/seeds.csv \
  -allowed data/seeds.csv -reverse -out results/upstream
```

| Option | Effect |
| --- | --- |
| `-source FILE` | Required seeds for either direction. |
| `-destination FILE` | Prune the search to paths connecting seeds to targets. Without any remaining targets, keep the reachable graph. |
| `-allowed FILE` | Exempt listed addresses from the degree limit. Pass the seed file here to exempt seeds. |
| `-forbidden FILE` | Stop expanding these addresses. They can still receive traced funds. This takes precedence over `-allowed`. |
| `-reverse` | Process partitions and transfers from latest to earliest and propagate from recipient to sender. |
| `-out PREFIX` | Required output prefix. Use a distinct prefix per run to avoid replacing earlier CSVs. |

Seeds are removed from the destination and forbidden sets. To stop expansion at a target, include it in both files.

## Tracing parameters

The [search](search/maingraph.go) uses edge time ranges, partition-local node IDs and address mappings across partitions. It loads the requested graph indexes together, then caches the selected pairs on disk. The [flow calculation](flow/graph.go) reads transfers one partition at a time and carries node balances across partitions.

| TOML field | Example | Meaning |
| --- | ---: | --- |
| `search.depth` | 10 | Maximum search distance in hops, from 1 to 255. |
| `search.out_degree_limit` | 100 | Skip expansion above this degree in the search direction, measured per partition. |
| `flow.activate_threshold` | 100 | Minimum amount in USDT for initiating or forwarding a flow. |
| `flow.age_limit` | 10 | Allow forwarding if any contributing path has fewer than this many hops. Valid values are 1 through 63. |
| `flow.label_limit` | 2000 | Deduplication threshold for source labels. The light entry point leaves source labeling disabled. |

For a finer observation window, set either or both environment variables `RQ2_TRACE_MIN_POS` (inclusive) and `RQ2_TRACE_MAX_POS` (exclusive) to decimal unsigned integers. Position is `(block_height << 16) | index`. This filter applies to transfers during flow propagation, after graph search.

## Output

Amounts are in USDT with two decimal places. Node balances are computed in the tracing direction as `total_in - total_out`. Seeds can have negative balances because they can initiate new flows. Node reports are sorted by decreasing balance, then by raw address bytes. The light entry point keeps the `label_len` and `label` columns at zero and empty.

| Suffix | Contents |
| --- | --- |
| `.alln.csv` | All activated nodes, including the seeds. |
| `.topn.csv` | First 100 nodes in the same order. |
| `.unknown.csv` | Nodes with more than 10,000 USDT remaining, excluding seeds and targets. |
| `.stop.csv` | Activated target addresses. |
| `.alle.csv` | Transfers with a positive traced amount, in processing order with the original on-chain endpoints. |
| `.alle.reversed.csv` | Upstream runs only. The same transfers with endpoints swapped to show the tracing direction. |

For each edge, `value` is the original amount and `used_value` is the amount attributed to the trace. In `age`, bit *k* represents a path of *k* hops. `age_list` expands the bitmap into pipe-separated hop counts. A merged flow advances all its ages together, so the list can include older paths beyond the forwarding limit.

**Reproducibility.** Upstream target pruning keeps each partition paired with its own address index. This corrects an ordering issue in the research code that could drop paths across partitions. The CSV builder assigns or checks unique transfer positions. When reading older datasets, transfers with identical positions have no guaranteed relative order.

## Storage format

The [reader](graph/graph.go) uses keys with a one-byte prefix, a big-endian 16-bit partition ID and the first eight bytes of Keccak-256 of the 21-byte TRON USDT contract address (`TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t`).

- `G` keys identify subgraphs. Each value contains consecutive MessagePack fields for partition ID, token bytes, packed time ranges, destination IDs, row offsets and a map from raw address strings to local IDs. The upper and lower 32 bits of each range hold the earliest and latest block offsets within the partition.
- `S` keys append the sender and recipient IDs as big-endian 32-bit integers. Each record starts with a big-endian 16-bit transfer count and one 16-bit byte length per transfer. Records hold up to 1,024 transfers. Continuation keys append a big-endian 16-bit sequence number starting at 1.
- Each transfer contains consecutive MessagePack fields for position, transaction index, transfer type, sender, recipient, token, raw amount, timestamp and transaction hash. The amount uses unsigned big-endian bytes with six decimal places. See the [decoder](graph/decode.go) for the field types.
