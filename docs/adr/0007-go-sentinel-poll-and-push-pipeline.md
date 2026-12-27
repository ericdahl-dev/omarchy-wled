# ADR-0007: Go `Source.Sentinel`, poll fallback type, and split push pipeline

**Date:** 2026-05-04  
**Status:** Accepted; items 2 and 3 changed on 2026-12-27, see the amendments  
**Supersedes context:** ADR-0003 for Python; Go differs intentionally.

## Decision

1. **`internal/source.Source` includes `Sentinel()`** — poll fallback is a compile-time requirement for every source implementation (contrast ADR-0003’s Python “convention only”).
2. **`internal/daemon.PollFallback`** encapsulates the blocking sentinel polling loop (interval + `PollTick`); `RunSentinelPollLoop` delegates to it.
3. **Push pipeline is split** — `PreparePushColors` (read + saturation + optional gradient strip) and `DeliverPreparedColors` (dedupe + HTTP + logging) replace an opaque monolith so CLI and TUI share one prepare/deliver path.

## Reason

- Prevents silent omission of poll support for new sources in Go.
- Makes the poll adapter explicit and testable by name.
- Separates color computation from WLED transport while preserving daemon/TUI behavior (strict vs silent errors documented on `PreparePushColors`).

## Consequences

- ADR-0003 remains historical documentation for the Python design; new work should reference this ADR for Go.

## Amendment (2026-12-27): one push module instead of prepare/deliver

Item 3 is replaced. `internal/push` has one call, `Pusher.Push(source, settings)`, used by the daemon, `-once` and the TUI preview.

The split kept one path only in part. The TUI computed its swatch colors a second time, two flags told the pipeline which caller it had, and the `skip` result hid an unreadable wallpaper from the retry.

- The module remembers address, brightness and colors, so a change to any of them is sent.
- `Push` returns the colors even when sending failed, so the TUI can show them next to the error.
- Every failure is an error. The daemon logs and retries it; `-once` exits 1.
- There is no transport interface yet. All device calls go through `wled.Device`, so one can be added there when a second kind of device exists (#65).

## Amendment (2026-12-27): one loop behind watching and polling

Item 2 is changed. `main` calls `Syncer.Run(ctx)`. It watches files, and polls when that does not work.

Debounce and retry existed once for each strategy, and `main` had to know that an error meant "start polling". Now `Run` has one loop with one debounce and one retry. The file watch and the poll fallback only say when something changed. The poll fallback is still its own type, `pollFallback`, but private to the package, and `RunSentinelPollLoop` and `PollTick` are gone.

`Sentinel()` stays in `Source`. A missing file is part of the fingerprint, not an error, so polling also pushes without `theme.name`.
