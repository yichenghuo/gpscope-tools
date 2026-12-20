# GPScope

This repository contains de-identified reimplementations of two tools we used to study
how guarantee platforms support the trade in fraud-enabling services on
Telegram.

- The [Telegram crawler](telegram/README.md) follows links from public
  channels and supergroups. Its PostgreSQL archive keeps the message version
  in which each link appeared, so you can go back to the post that led you
  to a group.
- [MFTracer for TRON](mftracer/README.md) traces USDT transfers forward or
  backward from a list of addresses. It reports how much of each transfer it
  attributes to the trace and where the funds remain.

The tools run independently. In the study, we reviewed Telegram posts to
verify group affiliations and identify addresses that platforms used for
deposits and refunds. MFTracer takes a list of addresses as input. It
doesn't extract them from the archive or assign them to platforms.

## Trying the code

Each directory is a separate Go module. Run the commands in its README from
that directory. Go 1.25 or later works for both.

The [crawler example](telegram/README.md#inspect-a-sample-archive) uses a
disposable PostgreSQL database to show what happens when a post is edited.
The [tracing example](mftracer/README.md#trace-two-transfers) follows two
payments across a block partition boundary. Both use synthetic inputs and
require no Telegram account or blockchain node.

The study's seed lists, message archive, address attributions and real transaction
graph are not included.
