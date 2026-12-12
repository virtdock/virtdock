# Notifications: problems that need attention

Date: 2026-12-12. Covers two repos: `virtdock` (the bell) and `alerts` (forwarding).

## Why

On virt2, a VM marked *Start automatically when the host boots* stayed off after a reboot.
libvirt tried and logged why (`Failed to autostart VM 'alpine': Cannot access storage file
'/mnt/nas/alpine.qcow2'`: the NAS pool wasn't mounted yet), but nobody saw it. The message
was only in the node's journal, which virtdock shows in the Logs tab when someone goes looking.
The alerts plugin's "Autostart VM not running" rule waits 10 minutes and can't say why.

Problems that happen while nobody is watching must reach the user, with the cause, without
digging through logs.

## Goals

- A bell in virtdock's header, on every install (no plugin needed), with a count of open
  problems and a list: what happened, on which node, when, the original message, and a link to
  the VM / pool / node / task concerned.
- virtdock detects the problems itself, once; the alerts plugin forwards them to its channels
  (ntfy, email, Slack, Discord, Telegram, webhook).
- Errors logged by libvirt at boot are found even though virtdock connects to the node after
  the boot.
- The alerts plugin's "Autostart VM not running" rule alerts after 3 minutes by default, not 10.

## Non-goals

- Not a log viewer: the Logs tab stays the place for everything; the bell holds only what needs
  someone to act.
- No per-user read state, no email/push from virtdock itself (that is the alerts plugin's job).
- No new delay settings in virtdock: delays belong to alert rules, which already have them.

## Anti-goals (fails even if it works)

- A noisy bell. If routine messages (a guest agent not answering, every few seconds) fill it,
  people stop looking, and we are back where we started.
- The same problem sent twice through the alerts plugin's channels because the bell and a rule
  both cover it (see "Overlap" below for the one accepted case).

## Approaches considered

1. **virtdock detects, the plugin forwards** (picked by the user). virtdock reads libvirt's
   log and its own events into one list, shown in the bell; the alerts plugin reads that list
   through virtdock's API and sends it to channels. One detector, every install gets the bell.
2. **Both detect independently.** Same journal-reading logic twice; they could disagree on
   wording and timing.
3. **The plugin detects, the bell only displays.** Without the plugin, libvirt errors would
   never show, which defeats the purpose.

## Decided with the user

- Approach 1.
- **Dismissing is shared:** a dismissed notification is gone for everyone, showing who
  dismissed it ("Roger dismissed it"). If the same problem happens again, it opens again for
  everyone.
- "Autostart VM not running" default delay: 3 minutes. Each rule's delay stays editable in
  Alerts → Rules, as today.

## Design

### Notification

Fields: id, kind, severity (`warning` / `error`), node, subject (type + name: vm, pool,
network, task, node), title (plain language), message (the original text, verbatim), first
seen, last seen, count, state (`open` / `dismissed`), dismissed by / at.

**Identity:** kind + node + subject (+ the original message with numbers and hex stripped, for
uncurated libvirt errors). A new occurrence of an open notification raises its count and last
seen. A new occurrence of a dismissed one reopens it (count starts again, dismissal cleared).

### Sources (virtdock)

1. **libvirt's journal on each node.** Units: `virtqemud`, `virtstoraged`, `virtnetworkd`,
   `libvirtd` (Debian/Ubuntu run the single `libvirtd`). Priority `err` and worse only.
   - **Curated messages** get a plain title and a link. At least:
     - `Failed to autostart VM '<vm>': <cause>` → "VM <vm> didn't start at boot" (error)
     - a pool failing to autostart/start → "Storage pool <pool> didn't start" (error)
     - `Cannot access storage file '<path>'` while starting a VM → "Disk of <vm> not found" (error)
     - a network failing to autostart → "Network <net> didn't start" (error)
   - **Everything else at `err` stays out of the bell** and remains in the Logs tab. Every
     notification needs someone to act; when a real problem turns out to be missing, it is
     added to the curated list. *(the user's choice; rejected: a user-extendable ignore list, or showing them in
     the bell without forwarding)*
   - **One root cause, one notification:** a `Failed to autostart VM '<vm>': <cause>` line
     absorbs the separate line libvirt logs just before it with the same cause (e.g. `Cannot
     access storage file ...`). A standalone `Cannot access storage file` line (it doesn't name
     the VM) is not its own notification. A pool that failed stays a separate notification:
     it has its own subject and fix. *(builder-check call)*
   - **No echoes of what a user just saw fail:** a journal line on the same node and subject
     within 60 s of a user's action through virtdock that failed (and showed a toast) is not
     a notification. Errors virtdock's own reads cause (e.g. the guest-agent query in
     `InterfaceAddresses`, `internal/hv/libvirt_ext.go:215`) never are. *(builder-check call)*
   - **VM crashed** comes from libvirt's lifecycle events, not the journal: a `stopped` event
     with reason `crashed`, or the `crashed` event. Today virtdock keeps only the state number
     (`internal/hv/hv.go`, `stateNames`), and a QEMU crash usually shows as `shutoff` with
     reason crashed, so the alerts plugin's "VM crashed" rule (state `crashed`) misses most
     real crashes. *(builder-check call: fix this here, see the alerts plugin section)*
   - **Reading back, not only following:** virtdock keeps the journal cursor per node and reads
     from it (`journalctl --after-cursor`), so a boot that happened while virtdock was away or
     before it reconnected is read completely. Without a cursor (first time: after upgrading, or
     a node just added): the current boot, but no further back than 24 hours, so a host that
     has been up for weeks doesn't fill the bell with long-solved problems. *(builder-check
     call)*
   - If the SSH user can't read the journal (not in `systemd-journal`/`adm`, see
     docs/nodes.md), one warning notification per node says so, with the fix.
2. **Failed background tasks** (the Tasks page's jobs): "Task <title> failed" (warning), linking
   to the task.
3. **Node unreachable** (status error) for 3 minutes or more: "Can't reach <node>" (error),
   with the connection error. Not when virtdock itself restarted or powered off the node, nor
   while the maintenance plugin has it in maintenance. Reaching the node again does not
   dismiss it; it records that it came back ("back since …"). *(builder-check call: the
   3 minutes follows the user's preference for the autostart rule)*
4. **virtdock's own `warn`/`error` activity entries** that are about background work (e.g.
   "couldn't turn on autostart for … on …" after a migration). Entries that echo a user's own
   action that already failed in front of them (a toast) are not notifications.

### Where it lives

- Stored in `<dataDir>/notifications.json` (same place as other state), so it survives
  restarts. Dismissed notifications are kept for 7 days, then dropped.
- Pushed to browsers over the existing SSE stream (`/api/events`) on a new topic, and to the
  live store in the web UI.
- API:
  - `GET /api/notifications`: open and recently dismissed, newest first. Viewer and up; also
    allowed for plugin tokens. The journal itself is admin-only on purpose
    (`internal/api/policy.go`: other services' secrets); notifications carry only the curated
    libvirt lines about VMs, pools and networks, whose details (paths, NAS hosts) viewers can
    already see on the Storage and VM pages. *(builder-check call)*
  - `POST /api/notifications/{id}/dismiss` and `POST /api/notifications/dismiss-all`:
    operator and up.

### The bell (web)

In the header next to the user menu: a bell icon with the count of open notifications (hidden
at 0; error colour if any is an error). Opens a panel:

```
 Needs attention (2)                         Dismiss all
 ─────────────────────────────────────────────────────────
 ● VM alpine didn't start at boot           virt2 · 13:01
   Cannot access storage file '/mnt/nas/alpine.qcow2'
   (as uid:107, gid:107): No such file or directory
   [Open VM]                                     [Dismiss]
 ─────────────────────────────────────────────────────────
 ▲ Task "Migrate lv-tw1" failed           fedora · 12:40
   ...                                   [Open] [Dismiss]
 ─────────────────────────────────────────────────────────
 Dismissed recently ▸
```

Viewers see the list without the dismiss buttons. Count ×N and "last at …" show for repeats.

### Alerts plugin

- **New rule "virtdock notifications"** (event kind, like "Task failed"): each new or reopened
  notification becomes an alert, sent to the rule's channels, with ack/mute as usual.
  Severity follows the notification's. Only notifications first seen after the plugin
  started are sent, like the "Task failed" rule today. *(builder-check call)*
- **Dismissal stays shared** *(builder-check call, following the user's "for everyone")*:
  - the alert stays open as long as the notification is open (not the one-day expiry other
    one-off alerts have, `eventTTL`), and closes when it is dismissed in virtdock;
  - dismissing the alert on the Alerts page dismisses the notification in virtdock (plugin
    tokens may: `PluginUser` gives them admin), recorded as dismissed by that user;
  - "I'm on it" (acknowledge) does not dismiss.
- **Overlap with existing rules is avoided by kind:** the rule does not forward failed tasks
  (the "Task failed" rule does) or node unreachable (the node-down rule does). It forwards the
  libvirt notifications, VM crashed, and virtdock's own errors.
- **"VM crashed" moves to this rule:** the old state-based rule misses crashes that end in
  `shutoff` (see Sources). It is retired; its saved settings (enabled, severity, channels,
  ignore list) carry over to crashes forwarded by the new rule. *(builder-check call)*
- **Accepted overlap:** "VM didn't start at boot" arrives at once with the cause; if the VM is
  still off 3 minutes later, "Autostart VM not running" follows. They say different things
  (the attempt failed / it's still off), so both stay.
- "Autostart VM not running" default delay 10 → 3 minutes. Saved settings that still hold the
  old default (10) move to 3; a value the user chose stays.
- Needs the virtdock version that has `/api/notifications`: raise `minVirtdock` in
  `plugin.json`.

## Constraints

- Nodes are reached over SSH (or local); reading the journal is `journalctl` through the
  existing transport, like the Logs tab. Some nodes may not grant journal access.
- Fedora uses per-driver libvirt daemons; Debian/Ubuntu a single `libvirtd`.
- virtdock must still work with no nodes reachable and with the plugin absent.

## Left to the builder

- How often the journal is polled (it should catch a boot failure within about a minute of the
  node being reachable) and how it fits the node's refresh loop.
- The exact regular expressions for the curated messages, verified against libvirt's real
  wording (the autostart one above is from virt2's journal, libvirt 12.6).
- Caps: most notifications kept, longest message stored.
- Visual details of the bell and panel, within the existing design system (Icon, badge,
  Dialog/popover patterns already in `web/src/lib`).
- Where in the alerts plugin's UI the new rule sits (category "virtdock").

