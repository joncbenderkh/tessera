# CLAUDE.md

Guidance for Claude Code (claude.ai/code) when working in this repository.

## What tessera is

`tessera` is a desktop dashboard written in Go. The window is a grid of
panels (tiles), and **every panel is a plugin**: the host ships with no
built-in panels and only handles layout, rendering, configuration, and
plugin lifecycle. Even the first-party panels (clock, system stats, and so
on) are plugins that use the same protocol as third-party ones.

**The content area holds nothing but plugin panels.** That includes
greetings, headings, captions, and explanatory text: if it appears in the
grid, a plugin provides it and the user can disable it. The host owns only
the window header (app name, layout selector, plugin status, edit-layout
toggle, theme toggle) and transient UI (edit-mode controls, toasts,
dialogs). Edit mode must be able to re-enable any disabled panel.

## Decisions

- **License:** GPL-3.0-or-later. `LICENSE` at repo root;
  `SPDX-License-Identifier: GPL-3.0-or-later` as the first line of every
  `.go` and `.proto` file.
- **Version:** starts at `0.1.0`. `./VERSION` is the single source of truth,
  embedded at build time (`//go:embed VERSION`); release tags `vX.Y.Z`
  mirror it.
- **Language / stack:** Go 1.25+, the minimum set by
  `google.golang.org/grpc` v1.84.0 (latest as of 2026-10-15, whose
  `go.mod` declares `go 1.25.0`; `gioui.org` v0.10.3 needs 1.24). The
  local toolchain is go1.27.2 (`/usr/local/go`).
  `github.com/shirou/gopsutil/v4` stays at v4.26.8, the last release
  that needs no more than Go 1.24; v4.26.9 needs 1.26.
- **Platform:** Linux only, for the host, the plugins, and the SDK
  (#49). macOS, Windows, and the BSDs are not built, tested, or
  released. The plugin protocol itself stays language- and OS-neutral
  on the wire. `internal/pluginhost/linux_only.go` stops
  builds for other systems of everything that imports it: the host,
  `cmd/build`, and the SDK's and plugins' tests. The SDK and plugin
  binaries still compile for them, unsupported.
- **GUI:** [Gio](https://gioui.org) (`gioui.org`), immediate mode. Gio needs
  cgo (Wayland/X11, EGL/Vulkan, xkbcommon), so the host binary is
  **not** `CGO_ENABLED=0`. CI needs the system dev packages, and the
  host is built natively per architecture. Plugins have no GUI
  dependency and stay `CGO_ENABLED=0`.
- **Plugin model:** out-of-process RPC in the style of
  `github.com/hashicorp/go-plugin`. Each panel is its own executable, which
  the host launches and talks to over gRPC. Protocol definitions live in
  `.proto` files, so non-Go panels are possible. Consequences:
  - A panel crash or hang must never take down the host. Use per-call
    deadlines, restart with backoff, and show an error tile in the panel's
    place.
  - Plugins **cannot draw Gio directly**. They return a *declarative view*
    (a small, versioned widget vocabulary such as text, stat/KPI, gauge,
    sparkline, table, and list) and the host renders it. Designing this
    view schema is the central architectural task. Keep it small and
    version it explicitly in the handshake.
  - Data flow: the host subscribes and the plugin pushes view updates over a
    server-streaming RPC. Polling is the fallback. Input events (click,
    scroll) go back to the plugin as RPCs.
  - Plugins are discovered from a plugins directory
    (`$XDG_DATA_HOME/tessera/plugins`, found with
    `github.com/adrg/xdg`), and each declares its name, version,
    protocol version, and config schema in the handshake. The host
    launches them with `github.com/hashicorp/go-plugin` itself.
- **Config:** one YAML file, `tessera/config.yaml` in the user config
  directory (`$XDG_CONFIG_HOME`, or `~/.config`), holds the
  theme and the themes' colours, the grid, panel placement and
  enabled state, and per-panel settings. YAML was the owner's
  choice over TOML and JSON: compact for a list of panels with
  nested settings, and it allows comments. It is parsed with
  `github.com/goccy/go-yaml` and decoded strictly so unknown
  fields are errors. goccy resolves some plain scalars by YAML 1.1 rules
  (`017` as octal, `<<` as a merge), so panel settings are taken out of
  its syntax tree and resolved by YAML 1.2's core schema in
  `internal/config/settings.go`, and the host writes the file with its
  own emitter. It is saved atomically (temp file and rename) and watched
  for changes through `fsnotify`. Rewrites by the host drop comments.
  The schema is versioned (`version: 1`); see `docs/config.md`.
- **Settings schemas:** plugins' config schemas (JSON Schema draft
  2020-12) are compiled and checked with
  `github.com/santhosh-tekuri/jsonschema/v6` (Apache-2.0), wrapped in
  `internal/config/schema.go`; no referenced document is ever loaded.
  A schema that does not compile checks nothing (the plugin checks its
  own settings), and a null setting means the plugin's default.
- **Command lines:** the host and `cmd/build` parse theirs with
  `github.com/spf13/cobra` (GNU-style `--flags`; stray arguments are
  errors), the owner's choice.
- **Driving the UI in tests:** `cmd/uidrive` talks to X directly with
  `github.com/jezek/xgb` (BSD-3-Clause) and its XTEST extension, for
  input and screenshots, rather than running xdotool or ImageMagick.
  It finds elements through Gio's semantic tree, which the host serves
  only with its hidden `--debug-socket` flag.
- **Weather data:** the `weather` plugin uses
  [Open-Meteo](https://open-meteo.com) (#22), the owner's choice: no
  API key or sign-up, worldwide, current conditions and a place-name
  search in one service. Its free tier is for non-commercial use, and
  its data is CC BY 4.0, which the panel credits.
- **Services panel:** the `services` plugin reads systemd over D-Bus
  with `github.com/coreos/go-systemd/v22` (Apache-2.0), the owner's
  choice (#23): the system's and the user's managers, the units the
  settings name and any other that has failed; Restart for the user's
  own services only, never system units.
- **Module path:** `github.com/joncbenderkh/tessera`.

## Layout

- `version.go`: package `tessera`, which embeds `./VERSION` as
  `tessera.Version`.
- `cmd/tessera`: the host (Gio window, layout, plugin manager). Its
  `layout.go` saves edit mode's changes one at a time, numbered, so
  those not yet in a config reloaded from the file are applied on top
  of it.
- `cmd/uidrive`: the developer tool that drives the host's window by
  element name on a private Xvfb display (see Commands).
- `internal/uidebug`: the window's semantic tree, served to
  `cmd/uidrive` on a Unix socket, and finding elements in it by name.
- `cmd/build`: the developer build: the host and every first-party
  plugin, installed into the plugins directory (`go run ./cmd/build`).
- `internal/config`: loading, validating, saving, and watching the user
  config, the layout and settings changes the window makes
  (`layout.go`), and checking settings against a plugin's config schema
  (`schema.go`). Every change to a config, from the window, its
  preview, a reload's replay or a save, goes through `Edit`
  (`edit.go`), which copies the config, validates the result and says
  whether it changed; each Change alters the copy in place.
- `internal/ui`: the host-owned UI drawn with Gio: the window header
  and its status's list of the panels needing attention (`status.go`),
  the grid and its tiles (placement in `Arrange`, the menu, the
  starting and error bodies, and edit mode's drags and keys), the
  edit bar, the plugins' views in them (`view*.go`), the button, the
  toast and dialog primitives, the Configure dialog's settings form
  (`configdialog.go`, made from the schema in `settingsform.go`), and
  the measures first-party plugins' tests use to check that a view
  fits a tile (`measure.go`). An
  element that takes input gives its semantics (class, label,
  description) in a `semanticArea` of its own, which keeps them
  readable by `uidebug`'s router; a scrolling list or grid marks the
  part that shows with `viewport`, to which `uidebug` cuts the
  elements in it, and a dialog's or popover's backdrop calls
  `modalLayer`, under which `uidebug` takes what was drawn before for
  covered (markers named in `internal/uimark`).
  `internal/ui/theme`
  holds the design tokens (the palette shown, spacing, radius, and
  type scales) taken from `docs/design`, and the embedded Fira Code
  (`fonts/`, SIL OFL 1.1) that all text is set in, so every machine
  has the same static weights: Gio cannot pick weights from a variable
  system font. Each weight is drawn two steps heavier than its name
  (Regular as SemiBold, the rest as Bold), since Gio draws small text
  without hinting and the light weights look faint.
- `internal/palette`: the colour tokens without the GUI: the built-in
  dark and light palettes, the colour syntax themes are written in,
  and the contrast check, shared by `internal/config` and the window.
- `internal/pluginhost`: finding, launching, describing, configuring,
  supervising, and shutting down plugins, one process per enabled
  panel: restarts with backoff, panel states, each panel's logs, its
  latest view (from Watch, or by polling Render), input events (a
  waiting scroll takes the newest range), and config changes while
  running (`Manager.Apply` starts, stops and reconfigures panels).
  Its tests run the test binary itself as a plugin whose behaviour
  follows its file name (`plugin_test.go`).
- `internal/plugintest`: runs a first-party plugin's test binary as the
  plugin, through `internal/pluginhost`, for its end-to-end tests.
- `proto/`: the plugin protocol. The `.proto` files and the Go code
  generated from them live in `proto/tessera/v1` (Go package
  `tesserav1`); `buf.yaml` and `buf.gen.yaml` sit in `proto/`. The
  protocol is described in `docs/protocol.md`. `limits.go` there is
  hand-written: the view limits and `Measure`, shared by the host and
  the SDK, which must follow `docs/protocol.md`.
- `sdk/`: the Go helper library plugin authors import, which hides the
  go-plugin/gRPC boilerplate: `Serve` with a `Plugin` description, a
  channel of views, callbacks for settings and events, and view
  builders. `sdk/example/counter` is a complete plugin, tested end to end
  through `internal/pluginhost`; the author guide is `docs/plugins.md`.
- `plugins/<name>`: first-party panels, each its own `main` package.
  `plugins/internal/zones` holds the time zone names the clocks accept.
  The panels that poll (`system`, `disk`, `network`, `processes`,
  `services`) share `plugins/internal/metric`.

## Commands

Use the local toolchain: `export PATH=/usr/local/go/bin:$PATH`.

- Build the host as `./tessera` and install every plugin in
  `plugins/` into the plugins directory, all renamed into place:
  `go run ./cmd/build`. `--no-host` skips the host, `--dest` picks
  another plugins directory, and `--run` starts the host afterwards
  with that directory as its `--plugins` (arguments after `--` go
  to it; Ctrl-\ still gives the host's goroutine dump, which does
  not close its plugins). A bare `go build` at the root builds the
  `tessera` library package and writes nothing.
- Try a UI change in the real window, never on the desktop: build with
  `go run ./cmd/build --dest <dir>`, then `go run ./cmd/uidrive start
  --plugins <dir> --config <file>` runs the host on a private Xvfb
  display with a copy of the config. Then `uidrive tree` lists the
  elements; `click NAME` (a label or description, as `tree` shows;
  `--nth` picks among several, `--class Button` keeps one class,
  and alone picks among all of it; `--at X,Y` gives a point instead;
  elements under a dialog or popover, or scrolled out of view, are
  refused), `hover`, `scroll`, `type TEXT`, and
  `key Return|Escape|ctrl+a…` act on them; `wait NAME [--gone]`
  waits; `shot` saves a PNG; `config` and `log` print the session's
  config file and host log; `stop` ends it. Sessions live in
  `$XDG_RUNTIME_DIR/tessera-uidrive/<name>` (`--session`), or without it
  `$TMPDIR/tessera-uidrive-<uid>/<name>`, which must be yours, mode 0700. It needs
  `Xvfb` (Fedora: `xorg-x11-server-Xvfb`).
- Build the host alone: `go build ./cmd/tessera`; `./tessera --version`.
- Test: `go test ./...`
- Vet: `go vet ./...`
- Format check: `gofmt -l .` (must print nothing).
- Lint: `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...`
- Regenerate protocol code after editing a `.proto`: `go generate ./proto`.
  It runs `buf` and the protoc plugins through `go run`, so no `protoc`
  install is needed. Generated files are committed.
- Refresh the clock plugins' list of time zone names from the
  toolchain's database:
  `go test ./plugins/internal/zones -run TestZoneList -update`.
  It is not part of `go generate`, so a new Go release does not fail
  CI's drift check. Run it with the `go.mod` minimum
  (`GOTOOLCHAIN=go1.25.0`): plugins built with it embed its time zone
  database for systems without one, so a zone only newer releases know
  would not load there. `TestZoneList` checks the list against the
  running Go's database, so CI's minimum-Go job catches one.
- Refresh the calendar plugin's table of Windows time zone names from
  CLDR (it downloads `windowsZones.xml` at the release pinned in
  `plugins/calendar/windowszones_test.go`):
  `go test ./plugins/calendar -run TestWindowsZones -update`, also
  with `GOTOOLCHAIN=go1.25.0`.
- Lint the protocol (from `proto/`):
  `go run github.com/bufbuild/buf/cmd/buf@v1.74.0 lint` and
  `go run github.com/bufbuild/buf/cmd/buf@v1.74.0 format -d --exit-code`.
- Check the protocol for breaking changes, with CI's rules, against the
  point where the branch left `origin/main` (from `proto/`, after
  `git fetch`):
  `go run github.com/bufbuild/buf/cmd/buf@v1.74.0 breaking --config '{"version":"v2","breaking":{"use":["FILE"]}}' --against "$(git rev-parse --path-format=absolute --git-common-dir)#ref=$(git merge-base HEAD origin/main),subdir=proto" --against-config '{"version":"v2","modules":[{"path":"proto"}]}'`.
- CI (`.github/workflows/ci.yml`) builds, tests, vets, and checks the
  `CGO_ENABLED=0` build on both the `go.mod` minimum and stable Go. On
  stable only, it also runs the format check, staticcheck, `buf lint`,
  `buf format`, `buf breaking` against the previous `main` (with the
  rules pinned in the workflow), a `go generate` drift check, and an
  SPDX header check. Pull requests must target `main`; CI fails on any
  other base. CI runs on Linux only. It does not run the host.
- Plugins and `sdk/` must also build with `CGO_ENABLED=0`.

The host needs Gio's system packages. On Fedora: `wayland-devel`,
`libxkbcommon-devel`, `libxkbcommon-x11-devel`, `libX11-devel`,
`libXcursor-devel`, `libXfixes-devel`, `libglvnd-devel`,
`vulkan-loader-devel`. Build with `-tags nox11` or `-tags nowayland` to drop a
backend.

## Releasing

1. Bump `./VERSION` in a PR and merge it.
2. Tag the merge commit on `main` and push the tag:
   `git tag v$(cat VERSION) && git push origin v$(cat VERSION)`.

`.github/workflows/release.yml` fails unless the tag equals `v` + `VERSION`.
It builds the host natively on linux/amd64 and linux/arm64,
cross-builds every `plugins/*` main package with `CGO_ENABLED=0` for
the same targets, and publishes the archives with `SHA256SUMS` and
generated notes as a GitHub release. On PRs that touch the workflow it
runs the builds without publishing.

## Status

The module and source skeleton exist (#4). The backlog is tracked in
itsaplan, the self-hosted tracker, as project `TESS` (`TESS-<n>`,
through the `itsaplan` MCP server); GitHub issues are closed and not
used for new work. The `#n` numbers in this section are the earlier
GitHub issues and PRs. CI (#5), the release workflow (#6), the config file
(#7), and plugin protocol v1 (#8) are in place. The host launches,
describes, and configures each enabled panel's plugin and shuts them
all down on exit (#12), and
supervises them: crashes and hangs restart with backoff, and each
panel keeps its state and logs (#13). It reads each panel's view, from
the Watch stream with its heartbeat or by polling Render, shows a
polled panel whose Render fails as stale, and passes input events on
(#14). The window has its header (app name, the layout selector,
plugin status, the Edit layout toggle, and a theme toggle), dark and
light themes saved in the config, and toast and dialog primitives
(#9). The grid lays the enabled panels out where the config puts
them, gaps kept (TESS-2), and, in windows that show fewer columns,
flowed or where each panel's `narrow` arrangement for that many puts
them, which edit mode there changes (TESS-12), as tiles with a title,
the plugin on hover, an options menu (Configure… and Disable panel),
and a body for starting and failed panels, with Restart and Logs;
config changes apply live (#10). A
live tile draws its plugin's view: every widget of view schema v1, in
`internal/ui/view*.go`, with tables and lists that scroll, send
activate and scroll events, and keep the row last activated (#11).
The Go SDK serves a plugin from a description, a channel of views,
and callbacks, with builders for every widget (#18).
The first first-party plugins are the text panels clock, greeting,
and notes (#19). The calendar panel lists the rest of today's events
from iCalendar feeds, from URLs or files, read-only (#21), and a world
clock shows up to four time zones (#50). The month panel shows the
current month with today highlighted (#51). The system panels system,
disk, network, and processes (#20) read /proc directly
and through gopsutil. Edit mode moves panels freely, snapped to
cells, and resizes them by any edge or corner, by dragging or with
the arrow keys, pushing the panels in the way down (TESS-2); it
disables them with an Undo, re-enables them and adds panels from a
bar above the grid, and saves each change at
once (#15). `go run ./cmd/build` builds the host and installs every
plugin, and the host's `--plugins` flag loads them from another
directory. Plugins declare the least body their views need, which
edit mode keeps panels to and Add panel grows them to, alongside the
default size; plugins are told the size they are shown at, and a
view that does not fit fades out where it is cut (#52). tessera
supports Linux alone (#49). `cmd/uidrive` drives the window by
element name on a private X display, for trying UI changes (#61).
Configure… opens a form made from the plugin's config schema, which
tries the settings on the live plugin before saving them; the host
checks every panel's settings against its plugin's schema before
configuring it (#16). The weather panel shows the current conditions
at a place from Open-Meteo (#22). A click on the header's plugin
status lists the panels needing attention, each with its Restart and
Logs; a window 1000 dp wide or narrower shows the status's dot alone
(#17). The services panel shows the state of systemd units, the
system's and the user's, and restarts the user's own (#23). The config's
`themes` overrides the built-in themes' colours and adds named custom
themes, which the header's theme toggle steps through; colours hard to
read are warned of, not refused (TESS-3). The config holds several
named layouts, each with its own grid, panels and settings, under
`layouts`; the header's selector switches between them, and edit
mode's Layout… makes, renames and deletes them (TESS-1).

## Git workflow

Never commit on or push to `main`; it is branch-protected on GitHub, and
local `pre-commit`/`pre-push` hooks reject it. Each change goes on its own
branch, in a worktree that sits beside `main/`, and lands through a PR.
PRs land as squash or merge commits; rebase merging is off on GitHub,
so `HEAD~1` on `main` is always the previous `main` (CI relies on this).

## Agent skills

### Issue tracker

Issues live in itsaplan as the `TESS` project, through the `itsaplan` MCP server; GitHub is code only. See `docs/agents/issue-tracker.md`.

### Triage labels

The five default triage labels (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`), as itsaplan labels in `TESS`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root, created when first needed. See `docs/agents/domain.md`.
