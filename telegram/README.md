# Telegram crawler and archive

Given a public channel or supergroup, the crawler reads its history from
newest to oldest and follows Telegram links it finds along the way. It saves
the messages and the crawl queue in PostgreSQL. If a post links to another
group, you can look up the version of the post that contained the link,
even after a later crawl picks up an edit.

This is a single-account version of the public-link traversal in Section
III-B of the paper. A mention alone doesn't establish that a group belongs
to a particular platform.

## Inspect a sample archive

Run the commands below from `telegram/` with Go 1.25 or later. You can run
`go test ./...` without Telegram credentials. The PostgreSQL test runs only
when you set `GPSCOPE_TEST_DSN`.

To try that test, use a fresh, disposable database. These commands assume
your local PostgreSQL role can create databases.

```sh
createdb gpscope_test
GPSCOPE_TEST_DSN='dbname=gpscope_test' go test -count=1 -run TestPostgresTraversal ./internal/storage
psql gpscope_test
```

The [test](internal/storage/postgres_test.go) simulates two communities that
link to each other. Two usernames point to the same group, so the crawler
reads that group's history only once per pass. On the second pass, it sees
that the first post has been edited and pinned.

In `psql`, run this query to find the versions of the post that mentioned
`@fixture_beta`.

```sql
SELECT m.peer_id, m.telegram_id, v.text, v.pinned
FROM gpscope.links AS l
JOIN gpscope.link_sources AS s ON s.link_id = l.id
JOIN gpscope.message_versions AS v ON v.id = s.message_version_id
JOIN gpscope.messages AS m ON m.id = v.message_id
WHERE l.kind = 'username' AND l.value = 'fixture_beta'
ORDER BY v.id;
```

Both rows refer to message 5 in peer 1. Only the second row has `pinned`
set to true. To read just the latest known version of each message, use
the [`gpscope.current_messages` view](internal/storage/schema.sql).

```sql
SELECT peer_id, telegram_id, text, pinned
FROM gpscope.current_messages
ORDER BY peer_id, telegram_id;
```

The test leaves the archive in place and refuses to reuse a nonempty
database. Exit `psql` with `\q`. Use a separate database for a live crawl.

## Start a crawl

Build the command and initialize an empty archive. `DATABASE_URL` accepts a
PostgreSQL URL or a connection string as shown below. Use a direct connection
and a role that can create a schema. The crawler holds a session-level lock
so that only one writer can use the archive at a time.

```sh
go build -o gpscope ./cmd/gpscope
createdb gpscope
export DATABASE_URL='dbname=gpscope'
./gpscope init
./gpscope status
```

Set `TELEGRAM_API_ID` and `TELEGRAM_API_HASH` in your environment using
your [Telegram application credentials](https://my.telegram.org/).
On the first run, sign in from a terminal with an existing account. You'll
be asked for your phone number, login code and, if enabled, your two-step
verification password.

Put one verified public seed per line in a private `seeds.txt` file. A
username, an `@mention` or a public Telegram URL will work. A link to a
single post starts a crawl of the channel's accessible history. Blank
lines and lines beginning with `#` are ignored.

The crawler [extracts references](internal/discovery/links.go) from message
text, embedded links and inline buttons. It [checks invitations](internal/telegram/client.go)
without joining and follows only public channels and supergroups it can
identify by Telegram ID. It never sends messages or downloads media.

One seed can lead to many unrelated groups. Start with a few steps and
check the queue counts before continuing.

```sh
./gpscope crawl -seeds seeds.txt -max-steps 10
./gpscope status
```

A step attempts to resolve one reference or fetch one page of history.
A page can require an extra request to confirm the channel is still public.
By default, the crawler requests 100 entries per page and waits at least
two seconds between discovery requests. Use `-page-size` (1–100) and
`-interval` (e.g. `5s`) to change these settings.

## Resume or revisit a crawl

If the run prints `exhausted=false`, the step limit left work in the queue.
Run `./gpscope crawl` from the same directory to continue until the queue
is empty, or set another step limit. You can interrupt a run with Ctrl+C.
The [archive writer](internal/storage/ingest.go) saves each page, its links
and the next page offset in one transaction. Telegram rate-limit waits
also survive a restart.

- `-seeds FILE` adds seeds to the existing queue. Repeating a seed preserves
  its progress.
- `-rescan` starts completed histories again at the newest page. It leaves
  pending pages in place and does not retry skipped links or unavailable
  histories. It also keeps previous username resolutions. If a username
  changes hands, use a fresh archive to resolve it again.
- `-raw-tl` also stores the binary Telegram payload for each message seen
  during this run. It is off by default.

An empty queue means the crawler has followed the references it could
access with this account. The archive can miss edits and deletions between
visits.

## Data handling

**Keep the session and archive private.** The file `.gpscope/session.json`
in the working directory grants access to the account. Each archive is bound
to one account. Even with raw payloads disabled, the database can contain
message text, sender IDs, invite links and access hashes. Protect the seed
file, database logs and backups as well. Limit collection and retention
to what your research protocol and Telegram's terms permit.
