# Database

virtdock keeps its state in a database:

| What | Collection |
|---|---|
| Users who signed in, their role, and the "sign out everywhere" epoch | `users` |
| Nodes added in the UI (nodes from the config file stay there) | `nodes` |
| Finished tasks (the last 200) | `jobs` |
| Placement rules | `placement` |
| Notifications in the bell, and how far each node's journal was read | `notifications`, `journal_cursors` |
| The session signing key, virtdock's own SSH key | `secrets` |
| Metric history: 1-minute and 1-hour averages for every node and VM | samples table |

Still kept as files in `dataDir`: the TLS certificate (`tls/`), trusted host keys
(`known_hosts`), plugins (`plugins/`), and a copy of virtdock's SSH key in `ssh/id_ed25519`
(ssh reads it from there; the database copy wins if they differ, and the other file is
kept as `id_ed25519.old`).

## Drivers

| Driver | Use it for | `database.url` |
|---|---|---|
| `sqlite` (default) | virtdock on a node or one pod: nothing to set up | a file path, default `<dataDir>/virtdock.db` |
| `postgres` | a shared database, managed backups, running several virtdock instances (see below) | `postgres://user:pass@host:5432/db?sslmode=require`, or a libpq `key=value` string |
| `mariadb`, `mongodb` | planned | |

```yaml
database:
  driver: postgres            # optional: guessed from the URL
  url: postgres://virtdock:${VIRTDOCK_DB_PASSWORD}@db.lan:5432/virtdock?sslmode=require
  history:
    minutes: 720h             # 1-minute averages, default 30 days
    hours: 9600h              # 1-hour averages, default 400 days
    # disabled: true          # keep only the in-memory hour (historySize)
```

`--database-url` / `$VIRTDOCK_DATABASE_URL` and `--database-driver` / `$VIRTDOCK_DATABASE_DRIVER`
override the config file.

virtdock creates and upgrades its tables itself (`virtdock_docs`, `virtdock_samples`,
`virtdock_schema`). With postgres, give it a database of its own, or a user whose
`search_path` points at a schema of its own. It needs `CREATE` on that schema the first time
it starts and after an upgrade that changes the schema. A virtdock older than the database's
schema refuses to start instead of damaging it.

The SQLite file holds secrets (the session key, virtdock's SSH key) and is created with mode
`0600`. Back it up with `sqlite3 virtdock.db ".backup backup.db"` (safe while virtdock runs) or
by copying it while virtdock is stopped.

## Upgrading from a virtdock without a database

Nothing to do. On its first start, virtdock imports `users.json`, `nodes.json`, `jobs.json`,
`placement.json`, `notifications.json`, `session.key` and `ssh/id_ed25519` from `dataDir`
into the database in one transaction, and renames the files to `*.imported`. They stay
there as a backup. Everyone stays signed in, because the session key comes along. If the
import fails (a damaged file, say), virtdock logs why, starts anyway, and tries again on the
next start.

To do it by hand, or into a database that isn't the configured one:

```sh
virtdock migrate                                    # data dir → configured database
virtdock migrate --to postgres://…                  # data dir → this database
virtdock migrate --data-dir /old/data --keep-files  # don't rename the files
virtdock migrate --force                            # import again (replaces same IDs)
```

## Moving to another database

`virtdock migrate --from` copies everything, the state and the metric history, from one
database to another. Stop virtdock first so nothing changes in between:

```sh
systemctl stop virtdock
virtdock migrate --from /var/lib/virtdock/virtdock.db \
                 --to 'postgres://virtdock:secret@db.lan:5432/virtdock?sslmode=require'
# then set database.url in the config and start virtdock again
```

It refuses a target that already has data unless you pass `--overwrite`.

In Kubernetes, run it as a one-off pod with the same `/data` volume, or copy the
SQLite file out with `kubectl cp` and run `migrate` locally.

## Metric history

Each node and VM is still sampled every `pollInterval`. The last `historySize` samples stay in
memory at full resolution, which is what the live graphs show. Each sample is also averaged
into a one-minute bucket. When the minute is over, that average is written, and the hour it
belongs to is recomputed from its minutes. Both writes are upserts, so a restart, or two
instances recording the same node, never double-count. Writes happen in the background, and
if the database is slow or down, averages are dropped (and logged) rather than stalling the
node connections.

`GET /api/nodes/{id}/metrics?from=<ms>&to=<ms>&points=<n>` (and the same for
`/domains/{vm}/metrics`) returns a range. The in-memory samples are used when they reach back
far enough. Otherwise minute averages are used for short ranges, and hour averages for longer
ones or once the minutes have expired. Buckets are merged so that there are at most about
`points` of them (default 500). A VM's history is stored by UUID, so it carries on after a
migration.

The first `?since=0` load (what the live charts fetch when they open) reaches back at least an
hour even just after a restart. Where memory doesn't reach yet, minute averages fill in, so the
5m to 1h charts don't start empty.

Rough size: a node or VM writes one row a minute, about 1.5 MB a month in SQLite.

## Several virtdock instances

With postgres, the state lives in one place, and the parts that must agree across
instances already do:

- users are read from the database on every request, so a role change or "sign out
  everywhere" on one instance applies to all of them at once;
- all instances use the same session key (cookies work on any of them) and the same SSH key;
- changes that check other records ("not the last admin") run in a transaction holding a
  postgres advisory lock;
- notifications, nodes, tasks and rules are written one record at a time, so one instance
  never overwrites another's records with its own stale list.

What still lives in each process, and is why the Helm chart keeps `replicas: 1` for now:
the connections to the nodes (each instance would poll every node), the live event stream
(an action on one instance isn't pushed to browsers connected to another), running tasks
and consoles, task IDs (`job-N` counts per process), and the in-memory lists of nodes,
notifications and placement rules, which are loaded at startup. Running replicas needs a
leader for background work (autostart retries, journal watching), cross-instance events
(postgres `LISTEN/NOTIFY`), and reloading those lists when another instance changes them.

## Adding a driver

A driver implements `store.Store` (`internal/store/store.go`): documents (JSON by
collection and ID, listed in insertion order), transactions serialised per collection, and
metric samples keyed by series, resolution and time bucket, with upsert. It registers itself
with `store.Register` in `init`, and `cmd/virtdock/database.go` imports it.

- **MariaDB/MySQL**: another dialect in `internal/store/sqlstore`: `?` placeholders,
  `ON DUPLICATE KEY UPDATE` upserts, `JSON` columns, `GET_LOCK` for the per-collection lock.
- **MongoDB**: one collection per virtdock collection (or one `docs` collection keyed by
  `{coll, id}`), a `seq` field for the order, a time-series collection for samples, and
  multi-document transactions (which need a replica set) for `Tx`.

Every driver must pass `storetest.Conformance` (see `internal/store/sqlstore/sqlstore_test.go`).
The postgres tests run when `VIRTDOCK_TEST_POSTGRES` holds a connection URL:

```sh
docker run --rm -d -p 5432:5432 -e POSTGRES_PASSWORD=pw postgres:17
VIRTDOCK_TEST_POSTGRES='postgres://postgres:pw@localhost:5432/postgres?sslmode=disable' \
  go test ./internal/store/...
```
