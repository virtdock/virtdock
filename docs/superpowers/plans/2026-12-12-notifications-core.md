# Notifications (virtdock core) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A bell in virtdock's header listing problems that need attention (VM didn't start at boot, pool/network didn't start, VM crashed, task failed, node unreachable), detected by virtdock itself, dismissable for everyone.

**Architecture:** A new package `internal/notifications` owns the list (identity, reopen, dismiss, persistence in `<dataDir>/notifications.json`, publish on the event bus) and the pure classification of libvirt journal lines. `internal/node` feeds it: a per-node journal watcher in the node session, crash lifecycle events, failed jobs, and node-unreachable tracking. `internal/api` exposes it; the web header shows a bell and a panel fed by SSE.

**Tech Stack:** Go (stdlib, `log/slog`, `regexp`), go-libvirt lifecycle events, Svelte 5 runes + TypeScript, vitest.

**Spec:** `docs/superpowers/specs/2026-12-12-notifications-design.md`

## Global Constraints

- Only these become notifications: the curated libvirt lines, VM crashed (lifecycle), failed tasks (not cancelled), node unreachable ≥ 3 minutes, virtdock's own background warn/error. Every other journal line stays in the Logs tab only.
- Journal units read: `virtqemud`, `virtstoraged`, `virtnetworkd`, `libvirtd`; priority `err` and worse (`-p err`).
- Without a saved cursor: current boot, no further back than 24 hours (`-b --since "-24h"`).
- Dismissing is shared; a dismissed notification that happens again reopens for everyone (count restarts, dismissal cleared).
- Dismissed notifications are kept 7 days, then dropped.
- `GET /api/notifications`: viewer and up, and plugin tokens. Dismiss endpoints: operator and up (plugin tokens are admin).
- Echo suppression window: 60 seconds. Node-unreachable delay: 3 minutes. Planned-reboot grace after virtdock's own power action: 15 minutes.
- Severity values: `"warning"`, `"error"`. Subject types: `"vm"`, `"pool"`, `"network"`, `"task"`, `"node"`.
- Copy (titles), exactly: `<vm> needs a look after moving to <node>` (post-migration warnings), `Node <id> wasn't loaded` (stored node skipped at startup), `VM <vm> didn't start at boot`, `Storage pool <pool> didn't start`, `Network <net> didn't start`, `VM <vm> crashed`, `Task "<title>" failed`, `Can't reach <node>`, `virtdock can't read the libvirt log on <node>`.

## Review Focus

1. **The same failure on every boot** (autostart VM on an unmounted NAS): one notification that reopens after dismissal on the next boot, not a new one per boot and not one per line. Test in Task 1 (reopen) and Task 2 (absorb).
2. **virtdock restarts while a node is down, or the node reboots while virtdock is down:** boot errors are still found on reconnect via the saved cursor; nothing from more than 24 h back on a first read. Test in Task 3.
3. **A user starts a VM whose disk is missing:** they see the toast; the bell stays quiet. Test in Task 3.
4. **A node rebooted from virtdock's power button** must not leave "Can't reach" behind; a 1-minute SSH hiccup must not either. Test in Task 4.
5. **Journal not readable** (SSH user not in `systemd-journal`): exactly one warning per node, not one per poll. Test in Task 3.

---

## File Structure

- Create `internal/notifications/store.go`: `Notification`, `Input`, `Store` (raise / dismiss / list / prune / cursors / persistence / publish).
- Create `internal/notifications/journal.go`: `JournalLine`, `Classify` (pure: lines → inputs).
- Create `internal/notifications/store_test.go`, `journal_test.go`.
- Create `internal/node/watch.go`: journal watcher, failed-action record, unreachable tracking, planned downtime.
- Create `internal/node/watch_test.go`.
- Modify `internal/hv/hv.go` (`Event.Detail`), `internal/hv/libvirt.go` (`Events`), `internal/hv/mock.go` (crash event).
- Modify `internal/node/manager.go` (`SetNotifications`, failed jobs), `internal/node/node.go` (session hooks), `internal/node/host.go` (`Power` planned downtime).
- Modify `internal/api/api.go` (routes), `internal/api/vm.go` (`failed` records actions), `internal/api/policy.go` (operator dismiss is default; nothing admin-only), create `internal/api/notifications.go`.
- Modify `cmd/virtdock/main.go` (create store, wire).
- Web: modify `web/src/lib/api.ts`, `web/src/lib/stores/live.svelte.ts`, `web/src/lib/shell/Header.svelte`, `web/src/lib/components/Icon.svelte` (add `bell`); create `web/src/lib/shell/NotificationsPanel.svelte`, `web/src/lib/notifications.ts` + `notifications.test.ts`.
- Docs: `docs/api.md` (endpoints), `docs/nodes.md` (journal access now also feeds the bell).

---

### Task 1: Notification store

**Files:**
- Create: `internal/notifications/store.go`, `internal/notifications/store_test.go`

**Interfaces:**
- Produces:
  ```go
  type Subject struct{ Type, Name string }            // json "type","name"
  type Input struct {
      Kind, Severity, Node string; Subject Subject
      Title, Message string; At time.Time
  }
  type Notification struct {
      ID, Kind, Severity, Node string; Subject Subject
      Title, Message string
      FirstSeen, LastSeen time.Time; Count int
      State string                 // "open" | "dismissed"
      DismissedBy string; DismissedAt time.Time   // omitempty
  }
  func New(path string, bus *events.Bus, now func() time.Time) *Store
  func (s *Store) Raise(in Input) Notification
  func (s *Store) Dismiss(id, by string) (Notification, error)   // ErrNotFound
  func (s *Store) DismissAll(by string) int
  func (s *Store) List() []Notification                          // open first, then dismissed; each newest LastSeen first
  func (s *Store) Cursor(node string) string
  func (s *Store) SetCursor(node, cursor string)
  var ErrNotFound = errors.New("no such notification")
  ```
  JSON field names: camelCase of the Go names (`firstSeen`, `dismissedBy`, …). Bus topic: `"notification"`, payload the changed `Notification`.

- [ ] **Step 1: Write the failing tests** in `store_test.go`:
  - `TestRaiseMergesSameIdentity`: two `Raise` with the same Kind+Node+Subject → one item, `Count == 2`, `LastSeen` = second `At`, `FirstSeen` = first.
  - `TestRaiseReopensDismissed`: Raise, Dismiss(id,"Roger"), Raise again → same ID, `State == "open"`, `Count == 1`, `DismissedBy == ""`.
  - `TestIdentityIgnoresNumbersForGenericKinds`: kind `"libvirt"` (reserved for future uncurated use) with messages differing only in digits/hex → one item. Curated kinds ignore Message for identity entirely.
  - `TestPruneDropsDismissedAfter7Days`: dismissed at t0, `now = t0+7d+1s` → gone from `List()`; an open item of the same age stays.
  - `TestPersistsAndReloads`: Raise + SetCursor("virt2","c1"), `New` on the same path → same items and `Cursor("virt2") == "c1"`.
  - `TestPublishesOnChange`: subscribe to the bus; Raise and Dismiss each publish topic `"notification"`.
- [ ] **Step 2: Run** `go test ./internal/notifications/ -run Test -v` → FAIL (package missing).
- [ ] **Step 3: Implement** in `store.go`. Identity key = `Kind|Node|Subject.Type|Subject.Name` (+ `|`+message with `[0-9a-fA-F]{4,}|\d+` replaced by `#` for kind `"libvirt"`). ID = first 12 hex of sha256(key). Save the whole state (`{"items":[…],"cursors":{…}}`) on every change with the tmp-file + rename pattern of `internal/node/jobstore.go:saveJobs` (0600, MkdirAll 0700); errors only logged. `List()` calls prune first. Cap: keep at most 500 items (drop oldest dismissed first); `Message` truncated to 4000 bytes.
- [ ] **Step 4: Run** the tests → PASS.
- [ ] **Step 5: Commit** `feat(notifications): store with shared dismissal and reopen`.

### Task 2: Journal classification

**Files:**
- Create: `internal/notifications/journal.go`, `internal/notifications/journal_test.go`

**Interfaces:**
- Consumes: `Input`, `Subject` (Task 1).
- Produces:
  ```go
  type JournalLine struct{ Time time.Time; Unit, Message string }
  func Classify(node string, lines []JournalLine) []Input   // lines oldest first
  ```

- [ ] **Step 1: Write the failing tests** (table test `TestClassify`), messages copied from real libvirt wording:
  - virt2's boot: `Cannot access storage file '/mnt/nas/alpine.qcow2' (as uid:107, gid:107): No such file or directory` then `internal error: Failed to autostart VM 'alpine': Cannot access storage file '/mnt/nas/alpine.qcow2' (as uid:107, gid:107): No such file or directory` → exactly one Input: kind `"vm-autostart"`, severity `"error"`, subject `{vm, alpine}`, title `VM alpine didn't start at boot`, message = the cause after `'alpine': `.
  - `Failed to autostart storage pool 'nas': <cause>` → kind `"pool-autostart"`, `{pool, nas}`, `Storage pool nas didn't start`.
  - `Failed to autostart network 'lan': <cause>` → kind `"network-autostart"`, `{network, lan}`, `Network lan didn't start`.
  - `Guest agent is not responding: QEMU guest agent is not connected` → no Input.
  - A standalone `Cannot access storage file …` with no autostart line after it within 5 s → no Input.
  - Any other line → no Input.
- [ ] **Step 2: Run** `go test ./internal/notifications/ -run TestClassify -v` → FAIL.
- [ ] **Step 3: Implement** `Classify`: three anchored-by-phrase regexes (`Failed to autostart VM '([^']+)': (.*)`, `Failed to autostart storage pool '([^']+)': (.*)`, `Failed to autostart network '([^']+)': (.*)`), optional `internal error: ` prefix. Absorbing the cause line is automatic: only autostart lines produce Inputs. `At` = the line's time. Before writing the pool/network regexes, check the wording against libvirt's source (`src/conf/virstorageobj.c`, `src/conf/virnetworkobj.c` or the driver's autostart helper, libvirt ≥ 9) and put the exact source string in a comment.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(notifications): classify libvirt autostart failures`.

### Task 3: Journal watcher on each node

**Files:**
- Create: `internal/node/watch.go`, `internal/node/watch_test.go`
- Modify: `internal/node/node.go` (start the watcher in `session` after the first `pollOnce`), `internal/node/manager.go` (`SetNotifications`), `internal/api/vm.go:53` (`failed`), `cmd/virtdock/main.go`

**Interfaces:**
- Consumes: `notifications.Store` (`Raise`, `Cursor`, `SetCursor`), `Classify`, `JournalLine`.
- Produces:
  ```go
  func (m *Manager) SetNotifications(s *notifications.Store)   // before Start; nil-safe everywhere
  func (m *Manager) RecordFailedAction(node, what string)      // called by api.failed
  func journalCmd(cursor string) string
  func parseJournal(out []byte) (lines []notifications.JournalLine, cursor string, err error)
  ```
  `Node` gets a back-reference set by the manager (`n.notes *notifications.Store`, `n.recent func(node, subject string, at time.Time) bool`).

- [ ] **Step 1: Write the failing tests** in `watch_test.go`:
  - `TestJournalCmdFirstRead`: `journalCmd("")` contains `-b`, `--since "-24h"`, `-p err`, `-o json`, `--show-cursor`, and `-u virtqemud -u virtstoraged -u virtnetworkd -u libvirtd`.
  - `TestJournalCmdAfterCursor`: `journalCmd("s=abc;i=1")` contains `--after-cursor='s=abc;i=1'` (shell-quoted) and not `-b`.
  - `TestParseJournal`: two JSON lines (`MESSAGE`, `_SYSTEMD_UNIT`, `__REALTIME_TIMESTAMP` in µs, `__CURSOR`) + `-- cursor: s=x` trailer → 2 lines in order, cursor `s=x`. Reuse `jstr` from `host.go` for byte-array messages.
  - `TestWatchRaisesAndSavesCursor`: mock transport returning virt2's two lines → store has one open `vm-autostart` item; `Cursor(node)` updated.
  - `TestWatchSuppressesUserEcho`: `RecordFailedAction(node, "start alpine")` at t, journal autostart line for `alpine` at t+30 s → no item; at t+61 s → item.
  - `TestWatchNoAccessWarnsOnce`: Exec output `No journal files were opened due to insufficient permissions.` / `Hint: You are currently not seeing messages from other users and the system.` on three polls → one `journal-access` warning, title `virtdock can't read the libvirt log on <node>`, message naming `systemd-journal` (see docs/nodes.md:33).
- [ ] **Step 2: Run** `go test ./internal/node/ -run 'TestJournal|TestParseJournal|TestWatch' -v` → FAIL.
- [ ] **Step 3: Implement**: the watcher runs in the session goroutine's context, only when `n.capabilities().Exec`, every 30 s and once right after connecting; each run `Exec(journalCmd(cursor))`, `parseJournal`, `Classify`, drop Inputs where `recent(node, subject.Name, at)` is true, `Raise` the rest, then `SetCursor`. `RecordFailedAction` keeps `(node, what, time)` for 60 s; `recent` matches when `what` contains the subject name as a whole word. `api.failed` calls `s.nodes.RecordFailedAction(n.ID(), what)`. In `main.go`: `notes := notifications.New(filepath.Join(cfg.DataDir, "notifications.json"), bus, time.Now)`; `mgr.SetNotifications(notes)`; pass `notes` to the API server (Task 5).
- [ ] **Step 4: Run** → PASS; also `go test ./internal/...`.
- [ ] **Step 5: Commit** `feat(node): watch each node's libvirt journal for problems`.

### Task 4: Crashes, failed tasks, unreachable nodes, background warnings

**Files:**
- Modify: `internal/node/manager.go:85,540,545,551` (background warnings), `internal/hv/hv.go` (`Event`), `internal/hv/libvirt.go:347-375` (`Events`), `internal/hv/mock.go:109` + its crash helper, `internal/node/node.go` (event loop at `session`, `run`), `internal/node/manager.go:335` (`startJob`), `internal/node/host.go:200` (`Power`), `internal/node/watch.go`
- Test: `internal/node/watch_test.go`

**Interfaces:**
- Consumes: `Store.Raise`.
- Produces: `hv.Event.Detail string` (`"crashed"` for stopped/crashed detail 2 and for event `crashed`, else `""`); `func (m *Manager) SetMaintenanceCheck(f func(node string) bool)`; `func (n *Node) expectDowntime(d time.Duration)`.

- [ ] **Step 1: Write the failing tests**:
  - `TestCrashEventRaises`: mock driver emits `{Domain:"web-01", Type:"stopped", Detail:"crashed"}` → item kind `"vm-crashed"`, severity `"error"`, title `VM web-01 crashed`, subject `{vm, web-01}`. `{Type:"stopped", Detail:""}` → nothing.
  - `TestFailedJobRaises`: a job whose fn returns `errors.New("boom")` → item kind `"task-failed"`, severity `"warning"`, title `Task "<title>" failed`, message `boom`, subject `{task, <job id>}`. A cancelled job → nothing.
  - `TestUnreachableAfter3Minutes`: status error at t, check at t+2m59s → nothing; at t+3m → kind `"node-unreachable"`, severity `"error"`, title `Can't reach <name>`, message = the connection error; only once per outage; on reconnect the item's message gets ` (back since 15:04)` appended via another `Raise` that keeps it open.
  - `TestPostMigrationWarningRaises`: the finish-up step after a migration fails to turn autostart on (fake ext driver `SetAutostart` error) → item kind `"virtdock"`, severity `"warning"`, title `<vm> needs a look after moving to <node>`, subject `{vm, <vm>}`, message = the existing log text. Same for the two other warnings in that function (`manager.go:540`, `:545`). Only these sites and `manager.go:85` (kind `"virtdock"`, subject `{node, <id>}`, title `Node <id> wasn't loaded`) raise; user-action errors (`api.failed`, `api.go:257`, `vm.go:1103`) never do.
  - `TestPlannedRebootNoUnreachable`: `Power(ctx,"reboot")` succeeded at t, status error t+1m … t+10m → nothing. `SetMaintenanceCheck` returning true → nothing.
- [ ] **Step 2: Run** `go test ./internal/node/ ./internal/hv/ -run 'TestCrash|TestFailedJob|TestUnreachable|TestPlanned' -v` → FAIL.
- [ ] **Step 3: Implement**: map `ev.Detail` in `libvirt.go` with `libvirt.DomainEventStoppedCrashed` and `libvirt.DomainEventCrashed`; mock emits `Detail:"crashed"` when it simulates a crash. Unreachable: in `run`, remember `errSince` on the first error; a 30 s ticker during the outage raises once when `now-errSince ≥ 3m`, unless `now < plannedUntil` (set by `Power` to now+15m) or the maintenance check says the node is busy. Maintenance check (wired in `main.go`): `GET /overview` of plugin `maintenance` through `rt.ServeProxy` into an `httptest.ResponseRecorder`, same JSON shape the alerts plugin reads (`alerts/internal/vd/client.go:200`); missing plugin → false.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(node): notify on crashes, failed tasks and unreachable nodes`.

### Task 5: API

**Files:**
- Create: `internal/api/notifications.go`, `internal/api/notifications_test.go`
- Modify: `internal/api/api.go` (routes, server gets `notes *notifications.Store`), `docs/api.md`

**Interfaces:**
- Consumes: `Store.List`, `Dismiss`, `DismissAll`.
- Produces:
  - `GET /api/notifications` → `200 []Notification`
  - `POST /api/notifications/{id}/dismiss` body optional `{"by": "Roger"}` (honoured only for plugin users; humans are recorded by their own name; plugin without `by` → plugin name) → `200 Notification`, `404` unknown
  - `POST /api/notifications/dismiss-all` → `200 {"dismissed": n}`

- [ ] **Step 1: Write the failing tests**:
  - In `policy_test.go` `TestRequiredRole`, add `"GET /api/notifications": auth.RoleViewer` and `"POST /api/notifications/{id}/dismiss": auth.RoleOperator`, `"POST /api/notifications/dismiss-all": auth.RoleOperator`.
  - In `notifications_test.go`, call the handlers directly with `httptest` and a request context carrying the user (`auth` package's context helper, the one `auth.UserFrom` reads): operator dismiss → 200 and `dismissedBy` = operator's name; plugin user (`Provider: "plugin"`) with `{"by":"Roger"}` → `dismissedBy == "Roger"`; human with `{"by":"x"}` → own name; unknown id → 404; GET returns the store's list as JSON (`[]` when empty, not `null`).
- [ ] **Step 2: Run** `go test ./internal/api/ -run TestNotifications -v` → FAIL.
- [ ] **Step 3: Implement** the handlers; operator minimum is the existing default for POST routes (check `policy.go` and add nothing to `adminRoutes`). Document the three endpoints in `docs/api.md` next to `/api/jobs`.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(api): notifications endpoints`.

### Task 6: The bell

**Files:**
- Create: `web/src/lib/shell/NotificationsPanel.svelte`, `web/src/lib/notifications.ts`, `web/src/lib/notifications.test.ts`
- Modify: `web/src/lib/api.ts` (types + `notifications`, `dismissNotification`, `dismissAllNotifications`), `web/src/lib/stores/live.svelte.ts` (`notifications` state, load in `start()`, SSE `notification` upsert), `web/src/lib/shell/Header.svelte` (bell before the theme toggle), `web/src/lib/components/Icon.svelte` (`bell`, Tabler path), `docs/nodes.md`

**Interfaces:**
- Consumes: the API of Task 5; SSE topic `notification`.
- Produces (`notifications.ts`):
  ```ts
  export function openCount(list: Notification[]): number
  export function bellLevel(list: Notification[]): 'none' | 'warning' | 'error'
  export function subjectHref(n: Notification): string | null   // vm → /nodes/<node>/vms/<name>, pool → /nodes/<node>?tab=storage, task → /tasks, node → /nodes/<node>
  export function upsert(list: Notification[], n: Notification): Notification[]
  ```

- [ ] **Step 1: Write the failing tests** (`notifications.test.ts`): `openCount` ignores dismissed; `bellLevel` is `'error'` if any open error, `'warning'` if only warnings, `'none'` if none open; `subjectHref` for each subject type (check the real route paths under `web/src/routes`, e.g. `routes/nodes/[id]/vms/[name]`); `upsert` replaces by id and keeps order open-first, newest `lastSeen` first.
- [ ] **Step 2: Run** `cd web && npx vitest run src/lib/notifications.test.ts` → FAIL.
- [ ] **Step 3: Implement**: the panel as in the spec's sketch (title + count, "Dismiss all", items with severity icon, title, node · time, message in mono, `×N · last at …` for repeats, Open link, Dismiss button; "Dismissed recently ▸" collapsed section). Dismiss buttons only for `operator` and up (`session.user.role`). Badge hidden at 0, error colour when `bellLevel === 'error'`. Close on outside click / Escape like the user menu in `Header.svelte`. In `docs/nodes.md:33`, add that the bell also needs the journal access.
- [ ] **Step 4: Run** `make check-frontend lint-frontend test-frontend` → all green.
- [ ] **Step 5: Commit** `feat(web): notifications bell`.

### Task 7: Whole check

- [ ] **Step 1:** `make precheck` → `✓ precheck passed`.
- [ ] **Step 2:** `make dev` (mock nodes): trigger a crash and a failed task in the mock; the bell shows them live; dismiss as operator; the same crash again reopens it.
- [ ] **Step 3: Commit** any fixes.
