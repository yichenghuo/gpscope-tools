# Building a graph from CSV

MFTracer can build a local Pebble database from TRON USDT transfers. It needs no network service or existing graph. The same executable builds the database and traces the funds.

## Try the example

Use Go 1.24 or later. Run these commands in a fresh checkout. If you already have a `config.toml`, keep your copy and check its `database.path` before building.

```sh
go build -o mftracer .
cp config.example.toml config.toml
./mftracer build -input examples/transfers.csv

./mftracer -start 7 -end 9 -source examples/source.csv -out results/downstream
./mftracer -start 7 -end 9 -source examples/target.csv -reverse -out results/upstream
```

The [example CSV](examples/transfers.csv) contains two synthetic transfers. A sends 20,000 USDT to B. In the next partition, B sends 5,000 USDT to C.

- In `results/downstream.alln.csv`, B has 15,000 USDT remaining.
- In `results/upstream.alle.csv`, the original 20,000 USDT transfer has a `used_value` of 5,000 USDT.

## Prepare your own transfers

Use one row per USDT transfer with a header. A four-column file is sufficient.

```csv
block,from,to,amount
7000100,TA4Wt1DUCqz6YegbnsmqsWC5uUfbdBqPxm,TA9pkx4DFxrEw8JZzUtyDrh2uAat1LDuJL,20000
8000101,TA9pkx4DFxrEw8JZzUtyDrh2uAat1LDuJL,TAF8dttxK5iPKbvYC626aDBytrWANpLRXp,5000.25
```

| Column | How to fill it |
| --- | --- |
| `block` | TRON block height from 0 through 65,534,999,999. |
| `from`, `to` | Sender and recipient in TRON Base58Check format. |
| `amount` | Positive decimal amount in USDT with up to six fractional digits. For example, enter `1.25` for 1.25 USDT. The amount in micro-units must fit in a signed 64-bit integer. |
| `index` (optional) | Unique transfer order within a block, from 0 through 65,535. If the column exists, fill it for every row. Assign separate indexes to multiple transfers from a single transaction. |
| `timestamp` (optional) | RFC 3339 timestamp such as `2024-01-01T00:00:00Z`. Missing values stay empty. |
| `tx_hash` (optional) | 64 hexadecimal digits, with or without `0x`. Missing hashes appear as 32 zero bytes in reports. |

Column order is flexible. The builder ignores extra columns and treats every row as USDT, so filter multi-token exports first. Blocks may appear in any order. When `index` is absent, the builder numbers transfers from zero in file order within each block. Preserve the original order within a block or supply explicit indexes. Timestamps are for reporting.

## Build and trace your dataset

Set `database.path` in [config.toml](config.example.toml) to a directory for the new dataset. For example, `path = "data/graph"` creates `data/graph/db/`.

```sh
./mftracer build -input transfers.csv
```

The command prints the transfer count and the exact `-start` and `-end` values to use for tracing. Each partition covers one million blocks. The range includes the first partition and excludes the end boundary. Missing partitions between the first and last input blocks receive empty indexes.

Use `-input -` to read CSV from standard input. The optional `-db DIR` overrides the configured dataset directory for the build. Without either a configuration file or `-db`, the builder uses `data/graph`. For tracing, set `database.path` to the same directory and provide a one-column seed file like [source.csv](examples/source.csv). The sample configuration traces amounts of at least 100 USDT. Lower `flow.activate_threshold` to trace smaller transfers.

**Storage and retries.** The builder refuses to overwrite an existing `db/`. Use a new directory for a new dataset. It sorts transfers in a temporary Pebble store under the chosen directory, so allow disk space for both the scratch store and the final database. Memory includes one partition's graph index and, when generating indexes automatically, one counter per distinct block. A failed import cleans up its temporary directory. Correct the reported CSV row and rerun the command.
