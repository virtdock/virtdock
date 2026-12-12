# Notifications (alerts plugin) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The alerts plugin forwards virtdock's notifications to its channels, keeps dismissal shared with virtdock's bell, replaces the "VM crashed" rule, and alerts on a stopped autostart VM after 3 minutes instead of 10.

**Architecture:** The plugin's virtdock client reads `GET /api/notifications` (from the core plan). A new event rule `virtdock-notifications` turns open notifications into alerts; they stay open while the notification is open and close when it's dismissed. Dismissing on the Alerts page calls virtdock's dismiss endpoint. Rule settings are migrated on load.

**Tech Stack:** Go (plugin backend), Svelte 5 (plugin UI).

**Spec:** `docs/superpowers/specs/2026-12-12-notifications-design.md` (in the virtdock repo). Repo for this plan: `/home/roger/dev/github/virtdock/alerts`. **Depends on** the core plan `2026-12-12-notifications-core.md` being merged (its API).

## Global Constraints

- Rule ID `virtdock-notifications`, name `virtdock notifications`, category `virtdock`, kind event, subject `notification`, enabled by default.
- Forwarded kinds: `vm-autostart`, `pool-autostart`, `network-autostart`, `vm-crashed`, `journal-access`, and any kind not listed below. Not forwarded: `task-failed` ("Task failed" rule covers it), `node-unreachable` ("Node unreachable" rule covers it).
- Severity: notification `error` → critical, `warning` → warning.
- Only notifications whose `lastSeen` is after the plugin's first successful read are sent (same "not news" rule as failed jobs, `engine.go:413-419`).
- Alerts from this rule do not expire after a day (`eventTTL`); they close with note `Dismissed in virtdock by <name>` when the notification is no longer open.
- `vm-autostart` default `For`: 3 (was 10). Saved settings with `For == 10` move to 3; other values stay.
- Rule `vm-crashed` is removed; if it was saved, its `Enabled`, `Nodes`, `Ignore` seed `virtdock-notifications` (only when that rule has no saved settings yet).
- `plugin.json` `minVirtdock`: the virtdock version that ships the core plan (next release after v0.0.15 at the time of writing; set it at release time).

## Review Focus

1. **virtdock older than the notifications API** (404 on `/api/notifications`): the plugin keeps working, the new rule simply sees nothing, and existing alerts of this rule are not resolved for lack of data. Test in Task 1 and Task 3.
2. **virtdock unreachable for a poll:** open alerts of this rule must not be closed as "dismissed". Test in Task 3.
3. **A dismissal that fails upstream** (virtdock down): the Alerts page shows the error and the alert stays open, so the two lists don't drift apart. Test in Task 4.
4. **A notification that reopens** after being dismissed: a new alert (new key), sent again. Test in Task 2.
5. **Upgrade with saved rules** containing `vm-crashed` and `vm-autostart` `For: 10`: migrated once, saved, and a user-chosen `For: 5` untouched. Test in Task 2.

---

### Task 1: virtdock client

**Files:**
- Modify: `internal/vd/client.go`, `internal/engine/engine.go:26-33` (`Source`)
- Test: `internal/vd/client_test.go` (create if missing), fakes implementing `Source` in `internal/engine/*_test.go`

**Interfaces:**
- Produces:
  ```go
  type Notification struct {
      ID, Kind, Severity, Node string
      Subject struct{ Type, Name string }
      Title, Message, State string
      FirstSeen, LastSeen time.Time
      Count int
  }   // json tags as in virtdock (camelCase)
  func (c *Client) Notifications(ctx context.Context) ([]Notification, bool, error) // ok=false on 404 (older virtdock)
  func (c *Client) DismissNotification(ctx context.Context, id, by string) error    // POST /api/notifications/{id}/dismiss {"by": by}
  ```
  `Source` gains both methods.

- [ ] **Step 1: Write the failing tests** with `httptest.Server`: list decodes fields; 404 → `nil, false, nil`; dismiss posts `{"by":"Roger"}` to the right path with the plugin token header the client already sends.
- [ ] **Step 2: Run** `go test ./internal/vd/ -v` → FAIL.
- [ ] **Step 3: Implement** with the existing `c.do` and `IsNotFound`. Update every fake `Source` in engine tests to compile (return no notifications).
- [ ] **Step 4: Run** `go test ./...` → PASS.
- [ ] **Step 5: Commit** `feat(vd): read and dismiss virtdock notifications`.

### Task 2: Rules: new rule, retire "VM crashed", 3-minute autostart

**Files:**
- Modify: `internal/rules/rules.go` (constants, `Defs`, `Complete`), `internal/engine/engine.go:192` (save after migration if changed)
- Test: `internal/rules/rules_test.go`

**Interfaces:**
- Produces: `const VirtdockNotifications = "virtdock-notifications"`; `func Complete(saved []Rule) (out []Rule, changed bool)` (callers updated).

- [ ] **Step 1: Write the failing tests**:
  - `TestDefaultsAutostartThreeMinutes`: `Default(VMAutostart).For == 3`.
  - `TestCompleteMigratesAutostartDelay`: saved `{vm-autostart, For:10}` → 3, changed; saved `For:5` → 5.
  - `TestCompleteRetiresVMCrashed`: saved `{vm-crashed, Enabled:false, Ignore:["test-*"]}` → no `vm-crashed` in output; `virtdock-notifications` has `Enabled:false, Ignore:["test-*"]`; changed. With a saved `virtdock-notifications` too → that one wins.
  - `TestNewRuleDefaults`: `virtdock-notifications` enabled, category `virtdock`, kind event.
- [ ] **Step 2: Run** `go test ./internal/rules/ -v` → FAIL.
- [ ] **Step 3: Implement**. Keep the `VMCrashed` constant only for migration (comment why); remove its `Def` and its case in `vmRule` (`eval.go:300`) and from `needDomains` (`engine.go:321`). Description of the new rule: "Problems virtdock found that need attention: VMs or pools that didn't start at boot, crashed VMs, and similar. Failed tasks and unreachable nodes have their own rules." `IgnoreHint`: "VM, pool or network names to leave alone".
- [ ] **Step 4: Run** `go test ./...` → PASS.
- [ ] **Step 5: Commit** `feat(rules): virtdock notifications rule; autostart alerts after 3 minutes`.

### Task 3: Evaluate notifications

**Files:**
- Modify: `internal/engine/eval.go` (`Snapshot`, `Evaluate`), `internal/engine/engine.go` (`collect`, `apply` event expiry)
- Test: `internal/engine/eval_test.go`, `internal/engine/engine_test.go`

**Interfaces:**
- Consumes: `Source.Notifications`.
- Produces: `Snapshot.Notifications []vd.Notification` (open ones, new since priming), `Snapshot.OpenNotifications map[string]bool` (all open IDs), `Snapshot.NotificationsOK bool`; alert key `virtdock-notifications|<id>|<firstSeen unix>`.

- [ ] **Step 1: Write the failing tests**:
  - `TestEvaluateForwardsNotification`: open `vm-autostart` for `alpine` on `virt2` → one Obs: Event, Title = notification title, Detail = message, Severity critical, Subject `alpine`, Since = firstSeen.
  - `TestEvaluateSkipsCoveredKinds`: `task-failed`, `node-unreachable` → no Obs.
  - `TestEvaluateIgnoreList`: rule `Ignore: ["alp*"]` → no Obs.
  - `TestNotificationsNotNewsAtStart`: first collect primes (no Obs for notifications already there); a later one with `lastSeen` after priming → Obs.
  - `TestAlertClosesWhenDismissedInVirtdock`: alert open; next snapshot `NotificationsOK` and id not in `OpenNotifications` → resolved with note `Dismissed in virtdock`; with `NotificationsOK == false` → stays open.
  - `TestNotificationAlertDoesNotExpire`: alert fired 25 h ago, still open upstream → still active.
  - `TestReopenedNotificationNewAlert`: same id, new `firstSeen` → new key, new alert.
- [ ] **Step 2: Run** `go test ./internal/engine/ -v` → FAIL.
- [ ] **Step 3: Implement**: fetch in `collect` when the rule is enabled; priming like `seenJobs`/`jobsPrimed` keyed by `id|lastSeen`; in `apply`, event alerts of this rule skip the `eventTTL` branch and resolve when the data is current and the id isn't open (the dismisser's name is in the notification list's dismissed item: use `Dismissed in virtdock by <dismissedBy>` when available).
- [ ] **Step 4: Run** `go test ./...` → PASS.
- [ ] **Step 5: Commit** `feat(engine): forward virtdock notifications as alerts`.

### Task 4: Shared dismissal from the Alerts page

**Files:**
- Modify: `internal/engine/api.go:138` (`Dismiss`), `internal/server/server.go:161`
- Test: `internal/engine/api_test.go`

**Interfaces:**
- Produces: `func (e *Engine) Dismiss(ctx context.Context, id, by string) error`.

- [ ] **Step 1: Write the failing tests**: dismissing a `virtdock-notifications` alert calls `Source.DismissNotification(ctx, <notification id from key>, by)` and then resolves locally; when that call fails, the error is returned and the alert stays active; other event alerts dismiss as before without calling virtdock.
- [ ] **Step 2: Run** `go test ./internal/engine/ -run TestDismiss -v` → FAIL.
- [ ] **Step 3: Implement**: call virtdock outside `e.mu` (find the alert under the lock, release, call, re-lock and resolve if still active). `server.go` passes the request context.
- [ ] **Step 4: Run** `go test ./...` → PASS.
- [ ] **Step 5: Commit** `feat(engine): dismissing a forwarded alert dismisses it in virtdock`.

### Task 5: UI, manifest, docs

**Files:**
- Modify: `ui/src/lib/AlertCard.svelte:15-27` (`'virtdock-notifications': 'alert'`, drop `vm-crashed`), `plugin.json` (`minVirtdock`), `README.md` (rules table: remove "VM crashed", add "virtdock notifications"; autostart delay 3 min; rule count in the intro line 7)

- [ ] **Step 1:** Make the edits; the rules tab groups by category already (`RulesTab.svelte:33`), so `virtdock` appears as its own group.
- [ ] **Step 2: Run** `make precheck` (or the plugin's `make test` + `cd ui && npm run check`) → green.
- [ ] **Step 3: Manual check** against `make dev` in virtdock with mock nodes: a mock crash shows in virtdock's bell and as an alert; dismissing on the Alerts page clears the bell; dismissing in the bell closes the alert within one poll.
- [ ] **Step 4: Commit** `feat: virtdock notifications in the alerts plugin`.
