# GPScope Telegram crawler and PostgreSQL archive

This research tool implements the public-link traversal in Section III-B of
*Guaranteeing Crime: Uncovering Telegram-Based Guarantee Platforms and the Fraud-as-a-Service Ecosystem They Underpin*.
Start with one or more public channels or supergroups that you have verified.
The crawler reads their accessible histories, follows Telegram references, and
records the message versions behind each discovery.

A link records an observation. It establishes no affiliation or ownership.
Researchers supply the seeds. Candidate search, root validation, attribution,
classification, and blockchain analysis are outside this release. The repository
contains no study seeds, accounts, or archived messages.

## Try the archive without Telegram

Build with Go 1.25 or later. Use a dedicated PostgreSQL database and a role
that can create a schema in it. The example assumes a local PostgreSQL connection
that already works with your OS account. The archive has been tested on PostgreSQL 14.

```sh
go build -o gpscope ./cmd/gpscope
createdb gpscope
export DATABASE_URL='dbname=gpscope'
./gpscope init
./gpscope status
```

`DATABASE_URL` accepts a PostgreSQL URL or libpq-style connection string.
Use a direct database connection. The writer holds a session-level advisory lock.
`init` creates the [schema](internal/storage/schema.sql) and can be repeated.
For a small synthetic traversal that needs no Telegram credentials, see [Tests](#tests).

## Crawl a verified seed

1. Use a dedicated, existing Telegram user account and an application ID and hash
   from [Telegram](https://my.telegram.org/). Supply `TELEGRAM_API_ID` and
   `TELEGRAM_API_HASH` through your environment. Keep credentials out of source files.
2. In a private working directory create `seeds.txt` with one verified username,
   `@username`, or Telegram link per line. Blank lines and lines starting with
   `#` are ignored. The crawler accepts public post URLs as references to their
   channel. An invite is checked without joining.
3. Start with a bounded run. The first sign-in prompts for a phone number, login
   code, and two-step verification password if enabled. Input is hidden.

```sh
./gpscope crawl -seeds seeds.txt -max-steps 10
./gpscope status
```

A step attempts one identifier resolution or one history page. A page missing
channel metadata requires an additional lookup to verify that the same ID
is still public. Both requests respect the interval. A single seed
can reach many unrelated communities. Check your research scope and counts
before continuing. To resume with the same database, session directory, and
environment, run the following command.

```sh
./gpscope crawl
```

The default run ends when both queues are empty. `exhausted=false` means a
step limit stopped the run with work remaining. Ctrl+C interrupts the run.
A page and the links discovered on it commit together. Telegram flood waits
are persisted across restarts. Other unexpected errors stop the run with the
current job pending.

| Crawl option | Behavior |
| --- | --- |
| `-seeds FILE` | Add seeds to the shared queue. Repeating a file preserves existing progress. |
| `-max-steps N` | Limit this run to N queue steps. Zero is unlimited. |
| `-page-size N` | Request 1–100 history entries per page, default 100. |
| `-interval DURATION` | Pause between discovery requests, default `2s`. |
| `-rescan` | Start completed histories again at the newest page. Pending cursors and previous link resolutions are preserved. |
| `-raw-tl` | Also retain individual message payloads in Telegram's binary TL format for this run. Disabled by default. |

## What the crawler observes

- [Discovery](internal/discovery/links.go) reads mentions, public links, and
  invitations from message text, hidden URLs, and inline URL buttons.
  Usernames are case-insensitive. Invite hashes are case-sensitive.
- [Resolution](internal/telegram/client.go) calls `contacts.resolveUsername`
  or `messages.checkChatInvite` as described in Appendix A2. It follows only
  publicly named channels and supergroups with a usable peer identity. Ordinary
  invitation previews without a concrete public channel, private chats, users,
  and bots are skipped. The client never joins a chat, sends messages, or
  downloads media.
- [Traversal](internal/crawl/run.go) deduplicates aliases by Telegram channel ID,
  including supergroups. It calls `messages.getHistory` from newest to oldest
  until an empty page, even when an intermediate page is short. Cycles do not
  restart completed histories. Queue exhaustion applies to the references that
  were accessible to this account during the run.
- [The archive](docs/archive.md) supports the history queries described in
  Appendix A4. It stores snapshots observed while paging, with optional rescans.
  It cannot reconstruct edits or deletions that occurred between observations.

This is a single-account adaptation of the collection code with an explicit
shared queue and a dedicated PostgreSQL schema. It uses the upstream Go
Telegram client. Use a fresh database for a different account or an independent
traversal. The schema is independent of the original deployment.

## Data handling

The released source is sanitized. **A live archive contains sensitive data.**
Message text, sender IDs, usernames, invite hashes, peer access hashes, and
optional TL payloads can identify people or expose restricted information.
Keep the database, database logs, seeds, backups, and `.gpscope/session.json`
private. The session file grants account access. Only one process should use a
session at a time. Choose a collection scope, retention period, and reporting
process appropriate to your research approval and Telegram's terms. Review
and redact outputs before sharing them.

## Tests

`go test ./...` uses synthetic inputs and makes no Telegram requests.
To exercise a two-peer cycle, alias deduplication, rollback, resume, and a
message edit, explicitly provide a fresh disposable database. The test leaves
its schema available for the [example queries](docs/archive.md) and refuses
to run again against an occupied database.

```sh
createdb gpscope_test
GPSCOPE_TEST_DSN='dbname=gpscope_test' go test -count=1 -run TestPostgresTraversal ./internal/storage
psql gpscope_test
```
