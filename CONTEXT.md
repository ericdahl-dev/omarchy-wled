# omarchy-wled — Domain Context

## Purpose

Sync color from an [Omarchy](https://omarchy.org) desktop environment to a [WLED](https://kno.wled.ge) LED device in real time. Watches for theme or wallpaper changes and pushes the new color over HTTP.

## Domain Glossary

**Color Source** — anything that can give LED colors, one for all or one per LED, and list the paths to watch for changes. Three concrete sources exist: `accent` (theme accent key), `fg` / `foreground` (same — maps to the **`foreground`** key in `colors.toml`, Omarchy’s UI/font color), `bg` (wallpaper average). In Go, `internal/source` implements this as the `Source` interface (`ThemeEntry` for TOML keys, `Wallpaper` for the background image, the only one with a gradient).

**Accent** — the highlight color defined in the Omarchy theme's `colors.toml`. Typically vivid but may be muted depending on the theme; boosted to 1.2× saturation by default.

**Theme** — an Omarchy color scheme. Lives under `~/.config/omarchy/current/theme/`. Accent/fg sources watch `~/.config/omarchy/current/` for writes to **`theme.name`** (theme switch) and **`theme/colors.toml`** (color edits), so updates are not missed when only one file changes. The `theme/` folder is watched as well, because a theme switch may replace it.

**Wallpaper / Background** — the current desktop background image, symlinked at `~/.config/omarchy/current/background`. Average color is computed by iterating all pixels in linear light (γ=2.2 decode → average → re-encode).

**WLED** — an open-source LED controller firmware. Accepts color via HTTP POST to `/json/state` with a JSON payload `{ on, bri, seg[0].col[0]: [r,g,b] }`. For a per-LED spatial strip, POST uses `seg[].i`: optional starting LED index, then one six-digit hex color per physical LED (see `wled.Device.PostStrip`).

**Push** — reading a color source, turning it into LED colors and sending them to one WLED device, unless the device already shows them. A push reports its colors even when sending failed. A failed push is retried. In Go, `internal/push`.

**Saturation boost** — scaling the HSV saturation channel before sending. Accent defaults to 1.2×; fg/bg default to 1.0×. Overridable via `-saturation`. While it is not set it follows the source (`config.AutoSaturation`), also in the TUI.

**Sentinel** — a string fingerprint that changes when the color source’s backing files change (e.g. `theme.name` / `colors.toml` mtimes, wallpaper symlink target). Exposed as `source.Source.Sentinel()` for the poll fallback and implemented per source type.

**Poll fallback** — when files cannot be watched (unusual on Linux), the daemon compares `Sentinel()` with the previous value once per second. Watching and polling only notice changes; one loop debounces, pushes and retries for both. The daemon does not go back to watching until it restarts.

**Seam** — the `source.Source` interface: `Read()`, `ReadStrip()`, `WatchPaths()`, `Sentinel()`. Adding a new source means implementing this interface only.

## File Layout

```
main.go                 — CLI entry: paths.Init, flags, daemon loop orchestration
internal/paths          — Omarchy + app paths under $HOME
internal/color          — colors.toml hex parse; HSV saturation scaling
internal/config         — the user's settings: keys, defaults, rules, config.toml load and save
internal/wallpaper      — image decode, γ pipeline, column→LED strip
internal/wled           — Device: HTTP JSON to WLED (solid, spatial seg.i, LED count)
internal/source         — Source interface; theme vs wallpaper implementations
internal/push           — source + settings → colors on the device; remembers what it shows
internal/daemon         — Syncer: Push (+ log) and Run, the one loop that debounces and retries; file watch or poll fallback behind it
internal/wledtest       — fake WLED device for tests
tui.go                  — Bubble Tea TUI (`omarchy-wled tui`): screen, and commands for everything that can wait
tui_form.go             — the form: keys → settings, focus order, slider steps; no terminal needed
tui_config.go           — brightness percent helpers, systemd helpers
main_test.go            — Go test suite
tui_config_test.go      — TUI config / systemd unit tests
omarchy-wled@.service   — systemd user service template
PKGBUILD                — AUR package definition (Go build)
```

## Key Paths (runtime)

```
~/.config/omarchy/current/theme/colors.toml   — accent/fg/bg hex values
~/.config/omarchy/current/theme.name          — rewritten on theme switch (watch trigger)
~/.config/omarchy/current/background          — symlink to current wallpaper image
~/.config/omarchy-wled/config.toml            — optional saved settings (ip, source, brightness, saturation, optional gradient)
```
