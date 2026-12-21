# Several virtdock instances

virtdock can run as several instances that share the work: replicas of a Deployment in
Kubernetes, or the Linux package on two or three machines. Every instance serves the UI and
the API, so a load balancer can send any request to any of them, and an instance can stop at
any time (an upgrade, a scale-down, a crash) without losing anything.

One virtdock needs none of this. It runs the same code with a cluster of one, in memory.

## Setting it up

Every instance needs the same **postgres** database ([database.md](database.md)). SQLite is
a file on one machine, and virtdock refuses to start with SQLite and a shared cluster.

| | Linux package | Helm chart |
|---|---|---|
| Database | `database.driver: postgres`, `database.url` | `database.driver: postgres`, `database.url` or `database.existingSecret` |
| Instances | Start virtdock on each machine with the same config | `replicaCount: 3`, or `autoscaling.enabled: true` (2 to 5 by default) |
| Address | `cluster.advertiseURL` if `http://<hostname>:<port>` isn't reachable from the others | Set by the chart (the pod's IP) |
| In front | Any HTTP load balancer (no sticky sessions needed) | The Service |

The instances find each other through postgres (`LISTEN/NOTIFY` and a table of leases), so
there's nothing else to run. Valkey (or Redis) can carry the messages instead
(`cluster.driver: valkey`, `cluster.url`). That takes the traffic off the database, but it's
optional.

`GET /api/cluster` (admins) shows the instances, the leader, and which instance polls each
node. `GET /api/readyz` answers 503 while an instance is stopping, and the chart uses it as
the readiness probe.

### Stopping

On SIGTERM an instance:

1. reports not ready, so the load balancer sends new requests elsewhere;
2. gives up its nodes and the leadership, and the others take them over at once;
3. lets running tasks (migrations, imports) finish for up to `drainTimeout` (10 minutes by
   default). Meanwhile it still answers requests, so their progress stays visible, and new
   tasks are refused with 503 (the UI retries on another instance). A second signal
   cancels the tasks at once;
4. stops.

The systemd unit allows 11 minutes for this (`TimeoutStopSec`). The chart sets
`terminationGracePeriodSeconds: 630`. If you raise `drainTimeout`, raise those too.

A crashed instance can't hand over. The others notice when its leases expire, after 15
seconds, and its running tasks are marked interrupted, as after a restart.

### Trying it locally

`make dev` runs one virtdock, as before: nodes added in the UI go into `config.yaml`
(`--writable-config`), so it never joins other instances.

To try several, use [compose.cluster.yaml](../compose.cluster.yaml): three instances, postgres,
valkey and a load balancer (Caddy), with the demo nodes.

```sh
make compose-cluster-up        # http://127.0.0.1:8080; each instance on 8081-8083
curl -s http://127.0.0.1:8080/api/cluster        # the leader, and who polls each node
docker compose -f compose.cluster.yaml stop virtdock-1   # the others take over at once
docker compose -f compose.cluster.yaml start virtdock-1
CLUSTER_URL=valkey://valkey:6379/0 docker compose -f compose.cluster.yaml up -d   # messages through valkey
make compose-cluster-down
```

## How it works

Read this before changing the code. The design is small on purpose: there are a few
patterns, and each part of virtdock uses them the same way.

### Who does what

| State | Where it lives |
|---|---|
| Users, nodes, tasks, notifications, placement rules, plugins, host keys, settings | The database: any instance reads and writes it |
| Live node data (status, VMs, metrics) | Each node is **owned** by one instance, which polls it and shares the result after every poll. The others hold a copy |
| Events for the browsers (SSE) | Published on the instance where they happen and forwarded to the others |
| Background work (plugins, history pruning, reaping tasks of dead instances) | The **leader**, one instance at a time |
| Running tasks | The instance that started them; the others see them through messages and the database |
| Open consoles and terminals | The instance the browser is connected to, over its own libvirt connection |

### The `cluster` package

[`internal/cluster`](../internal/cluster) knows nothing about virtdock. It offers:

- **`Backend`** is the interface over the transport: `Publish`/`Subscribe` (messages, best
  effort) and `Acquire`/`Release`/`List` (leases that expire unless renewed). There are three
  implementations:
  - `memory`: in process, used for one instance and in tests;
  - `pgcluster`: postgres `LISTEN/NOTIFY`, with large messages compressed or stored in a
    table;
  - `valkeycluster`: pub/sub, plus leases as Lua scripts.

  Each one passes the same conformance tests ([`clustertest`](../internal/cluster/clustertest)).
- **`Cluster`** is this instance's view, built on a Backend:
  - who is alive: each instance renews an `instance/<id>` lease every 5 seconds;
  - who leads, and `OnLeader(fn)` to run work only there. `fn` gets a context that ends
    when leadership does;
  - `Handle(topic, fn)` and `Send(topic, v)` to talk to the others. A message never comes
    back to its sender;
  - `Drain` and `Stop` for the shutdown above.
- **`Shard`** spreads keys over the instances by rendezvous hashing. When an instance comes
  or goes, only its own keys move. A lease per key makes sure that two instances never both
  think they own it, even while their views of the membership differ for a moment. The node
  manager uses one Shard with a key per node.

Messages are hints, not the truth: a receiver that missed some (a reconnect) gets
`cluster.TopicResync` and reloads from the database. That's why each feature keeps its state
in the database and uses messages only to say "this changed".

### The patterns

Each shared feature follows the same three steps. [`notifications/store.go`](../internal/notifications/store.go)
is the shortest example:

1. **Write the database in a transaction.** Use read-modify-write where it matters; a
   revision number (`Rev`) lets receivers ignore stale updates.
2. **Publish locally and `Send` to the others.** Use `bus.PublishLocal` for this
   instance's browsers and `cluster.Send` for the other instances. `bus.Publish` does both.
3. **`Connect(c)` registers the handlers.** They apply what others send, and on
   `TopicResync` they reload from the database.

Owner and leader checks are there so that each piece of work happens once:

- **Owned nodes** ([`node/cluster.go`](../internal/node/cluster.go)): only the owner polls
  a node, follows its events, reads its journal and raises notifications about it.
  Other instances keep a connection for user actions (start a VM, open a console). If an
  action changes what the owner sees, they ask the owner to poll again (`node.signal`).
- **Leader-only work**: `OnLeader` for loops, and `cl.IsLeader()` as a gate, for example
  in `history.PruneIf`. The API forwards plugin requests to the leader
  ([`api/cluster.go`](../internal/api/cluster.go)), because plugins run there.

### Topics

| Topic | Sent by | Means |
|---|---|---|
| `events` | `events.Bus` | An event for the browsers (the SSE stream) |
| `node.state` | Node owner | A node's status, VMs and new metric samples, after each poll |
| `node.hello` | A starting instance | "Send me the state of the nodes you own" |
| `node.signal` | Any instance | To the owner: poll now / recheck / expect downtime |
| `nodes.changed` | Any instance | A node was added, changed or removed |
| `placement` | Any instance | Placement rules changed |
| `job`, `job.cancel` | Any instance | A task's progress, or a request to cancel it |
| `action.failed` | Any instance | A failed user action, for the owner's watch |
| `notification` | Any instance | A notification changed |
| `hostkeys` | Any instance | A host key was trusted |
| `plugins.changed`, `plugins.status`, `plugins.maintenance` | Leader / any | Installed plugins, their status, nodes busy in maintenance |
| `auth.failed` | Any instance | A failed sign-in, for the rate limits |

### Plugins

Only the leader runs plugin backends. The list of installed plugins is in the database, and a
new leader downloads any package it doesn't have. Plugins keep their data in virtdock through
the storage API (`/api/plugin-data`, see [plugins.md](plugins.md)), not on the leader's disk.

## Testing

Every test runs with the in-memory backend. Several `Cluster`s on one `Hub` behave like
separate instances, so `go test -race ./...` covers failover, handover and the node
manager across instances (`internal/node/cluster_test.go`).

The postgres and valkey backends, and the postgres store, are also tested against real
servers when these are set:

```sh
docker run --rm -d --name vd-test-pg -e POSTGRES_PASSWORD=test -p 127.0.0.1:55432:5432 postgres:17
docker run --rm -d --name vd-test-valkey -p 127.0.0.1:56379:6379 valkey/valkey:8
export VIRTDOCK_TEST_POSTGRES='postgres://postgres:test@127.0.0.1:55432/postgres?sslmode=disable'
export VIRTDOCK_TEST_VALKEY='valkey://127.0.0.1:56379/0'
go test -race ./internal/cluster/... ./internal/store/...
```

These include the reconnect tests: the server drops the connection, and the backend must
come back and send `TopicResync`.
