# Update channel (Releases / Main) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a Main update channel. Behind a Developer options switch, a
Sengu system then follows `ghcr.io/kairos-io/sengu:<flavor>-main`, a tag
CI moves after each green push to main.

**Architecture:**
- CI stamps each main build `main-<run>-<YYYYMMDD>-<sha7>` and pushes it
  as `<flavor>-main` after that flavor's checks pass. It never moves the
  tag backwards and deletes the image it replaced.
- The root updater daemon (`cmd/sengu`) keeps a channel setting in `/oem`.
  On Main, it compares the remote stamp's run number with its own.
- Sengu System adds the switch, the picker and two confirmations.

**Tech Stack:** Go (pure Go `cmd/sengu`, Gio `cmd/sengu-system`), D-Bus +
polkit, GitHub Actions, bash.

**Spec:** `docs/superpowers/specs/2026-12-10-update-channel-design.md` (approved; read it whole).

## Global Constraints

- Stamp format, exactly: `main-<run>-<YYYYMMDD>-<sha7>`.
  - `<run>` is the Desktop Images workflow's `github.run_number`, in
    decimal with no leading zeros.
  - `<YYYYMMDD>` is the run's date, in UTC.
  - `<sha7>` is the first 7 hex characters of `github.sha`.
  - Order by `<run>` as a number, and by nothing else.
- Tag, exactly: `<IMAGE_REPO>:<flavor>-main`.
  - Flavors: sway, i3, niri, cosmic and server, full line only.
  - Never uki, vm or agent.
- Channel file: `/oem/97_sengu_channel.yaml`, which holds
  `sengu_channel: {channel: main}`.
  - A key that yip ignores.
  - Values: `releases` or `main`.
  - A missing, unreadable or unparseable file, or any other value, means
    `releases`, with one log line.
- Main is refused on Trusted Boot (`rel.TrustedBoot`), the agent, and an
  unmanaged system. It is allowed on every other desktop and on the server.
- Main trusts by name only: the channel is `main`, the reference is
  exactly `<rel.ImageRepo>:<rel.Flavor>-main` by tag (no digest), the
  flavor label equals `rel.Flavor`, the version label is a main stamp,
  and the image is not uki. On Releases, `-main` is never trusted by name.
- Releases on a main build:
  - The latest release is offered as a "return", never as an update.
  - Automatic updates never install it.
- The hold stays one file (`/usr/local/sengu-update/autoupdate-hold`)
  holding one value, a release tag or a stamp.
  - It is compared only with values of the same kind; a value of the
    other kind is ignored.
  - It only stops the automatic run.
- Changing the channel uses polkit `io.kairos.sengu-update.settings`
  (admin only, no Flatpak callers), the action of `SetAutoUpdate` and
  `SetBootMenu`.
- Developer options: per user, no polkit, off by default.
  - It cannot be turned off while the channel is `main`.
  - It is never shown on Trusted Boot; that system gets the line instead.
- UI strings, exactly as the spec writes them:
  - "Developer options"
  - "Channel"
  - "Releases"
  - "Main (development builds)"
  - "Switch to Releases first."
  - "Development builds are not available with Trusted Boot."
  - the two dialog texts and their buttons
  - "Sengu `<stamp>` · development build"
  - "A newer development build was published. Check again."
- Every user-visible string goes through `pkg/i18n`, then:
  - `go run ./tools/i18n update`
  - translate it in `it.po` and `es.po`
  - `go run ./tools/i18n check` passes
- Follow AGENTS.md:
  - the repo's commit style, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`
  - the user guide changes in the same change as the feature
  - `cmd/sengu` stays pure Go
- `cmd/sengu-system` needs Gio's C dependencies. Where the host cannot
  compile it, run its tests in Docker the way CI's job for it does (read
  `.github/workflows/ci.yml`). Remove any image you build for that. The
  disk is small.

## Review Focus

1. **Main chosen before any `-main` tag exists** (first rollout, or a
   flavor CI skipped): the page says "No development build is published
   yet". It is not an error state, and the automatic run records
   up-to-date. Pinned in Task 3 and Task 4.
2. **A tag moved between Check and Apply** (CI deleted the reviewed
   digest): Apply fails with "A newer development build was published.
   Check again." and runs a Check. It never installs the new digest
   unreviewed. Pinned in Task 3.
3. **An old CI run re-run after a newer one published**: the tag does not
   move backwards, and the delete never touches a digest still tagged.
   Pinned in Task 5.
4. **A hold of the other kind**:
   - a tag held while on Main;
   - a stamp held while on Releases;
   - a passive boot after a return to Releases, with a history that mixes
     tags and stamps.

   A hold never blocks the wrong kind, and a passive boot holds what it
   left. Pinned in Task 4.
5. **Return to Releases offline, or with no release**: the channel still
   switches, nothing installs, and the page says why. Developer options
   cannot be turned off while on Main. Pinned in Task 6.

---

### Task 1: The build stamp, and whether kairos-init takes it

**Files:**
- Modify: `pkg/isorelease/release.go`
- Test: `pkg/isorelease/release_test.go`
- Modify: `Dockerfile` (the `kairos` stage, ~line 7950-8040), `Makefile` (VERSION, ~line 92)
- Spike notes: the task report

**Interfaces:**
- Produces, in `pkg/isorelease`:
  - `const MainTagSuffix = "main"`
  - `func MainStamp(run int, date time.Time, sha string) string`
  - `func IsMainBuild(v string) bool`
  - `func MainRun(v string) (int, bool)`
  - `func MainNewer(candidate, current string) bool`: true only when
    both are main builds and the candidate's run is greater
  - `func MainTag(flavor string) string`, which returns `flavor + "-main"`
  - `func (r Release) MainImage() string`, which returns `ImageRepo + ":" + MainTag(Flavor)`
- Produces, in Make and the Dockerfile: `make VERSION=<stamp> image` builds
  an image whose `/etc/sengu/release` `VERSION`, `io.kairos.sengu.version`
  label and splash all carry the stamp.

- [ ] **Step 1: Write the failing tests** in `release_test.go`:
  - `TestMainStamp`: `MainStamp(1234, time.Date(2026,12,10,15,0,0,0,time.UTC), "3f018407abc")` gives `"main-1234-20261210-3f01840"`.
  - `TestIsMainBuild`:
    - true for that value and `main-1-20260101-abcdef0`;
    - false for each of `v0.1.0`, `main`, `main-01-20261210-3f01840` (leading zero), `main-12-2026121-3f01840`, `main-12-20261210-3F01840` (uppercase), `main-12-20261210-3f0184`, `""`.
  - `TestMainRunAndNewer`:
    - `MainNewer("main-10-…","main-9-…")` is true, and the reverse false;
    - an equal run gives false;
    - false whenever either side is a release tag;
    - `isorelease.IsTag(stamp)` stays false, and `Newer(stamp, "v0.1.0")` stays false (unchanged).
  - `TestMainImage`: a Release with ImageRepo `ghcr.io/kairos-io/sengu` and Flavor `niri` gives `ghcr.io/kairos-io/sengu:niri-main`.
- [ ] **Step 2: Run** `go test ./pkg/isorelease/ -run 'Main' -v`. Expected: FAIL, undefined.
- [ ] **Step 3: Implement** the Interfaces block. Use one regexp,
  `^main-([1-9][0-9]*)-([0-9]{8})-([0-9a-f]{7})$`, and nothing else
  parses stamps.
- [ ] **Step 4: Run** `go test ./pkg/isorelease/...`. Expected: PASS.
- [ ] **Step 5: Spike (decides the Dockerfile change).**
  - Build one flavor with a stamp:
    `/usr/bin/make DESKTOP=i3 GPU=full VERSION=main-1-20261210-abcdef0 CACHE_REF=ghcr.io/kairos-io/sengu:buildcache image`.
    i3 is the fastest. The Makefile's comment shows the VERSION form; if
    VERSION goes through a semver check there, note it.
  - Then read, from the image:
    - `/etc/kairos-release`
    - `/etc/sengu/release`
    - the splash file
    - the labels (`docker inspect`)
    - `kairos-agent version` inside the image, if it prints one
  - Read kairos-init's source at the version the Dockerfile pins (find the
    `kairos-init` stage) for any semver parse of `--version`.
  - Decide:
    - If the build passes and nothing parses the value as semver, keep
      `--version "${VERSION}"`.
    - Otherwise add `ARG KAIROS_VERSION` and pass it to kairos-init. It
      defaults to `${VERSION}`; for a stamp the Makefile sets it to
      `v0.0.0-main.<run>`. Sengu's own three files still carry the stamp.
  - Record the evidence and the decision in the report.
  - Remove the built image afterwards (`docker rmi`). Do not prune the
    build cache.
- [ ] **Step 6: Commit**: `feat(update): name and order main build stamps`.
  Include the Dockerfile and Makefile change if the spike needed one.

### Task 2: The channel setting, its bus methods and the CLI

**Files:**
- Create: `cmd/sengu/channel.go`, `cmd/sengu/channel_test.go`, `cmd/sengu/channel_cli.go`
- Modify: `cmd/sengu/dbus.go` (the introspection XML and the method table, next to `BootMenuStatus`/`SetBootMenu`), `cmd/sengu/main.go` (dispatch `update channel`, next to `update auto`), the usage text, `test/polkit/check-polkit-rules.sh` (only if the methods list is checked there)
- Test: `cmd/sengu/channel_test.go`

**Interfaces:**
- Consumes: Task 1's `isorelease` functions.
- Produces:
  - `type Channel string`, with `const ChannelReleases Channel = "releases"` and `const ChannelMain Channel = "main"`
  - `var channelOEM = "/oem/97_sengu_channel.yaml"`
  - `func loadChannel() Channel`
  - `func saveChannel(c Channel) error`: a temp file renamed over the
    old one, as `setAutoUpdate` writes its file
  - `func channelRefusal(rel Release) string`: "" when Main is allowed,
    otherwise the sentence:
    - "Development builds are not available with Trusted Boot."
    - "This system does not take updates."
    - "This system has no Sengu release file."
  - Daemon: `func (d *Daemon) Channel() Channel`
  - Daemon: `func (d *Daemon) SetChannel(ctx context.Context, c Channel) error`:
    - checks the value;
    - refuses `main` with `Refused` and `channelRefusal`;
    - writes the file, updates `d.channel` and runs a `Check`;
    - setting the current value is a no-op without an error.
  - D-Bus `ChannelStatus() a{sv}`, with keys `channel` (s), `available`
    (b), `reason` (s, empty when available) and `installed_main` (b: the
    installed VERSION is a stamp). Open to all.
  - D-Bus `SetChannel(s)`, behind polkit `io.kairos.sengu-update.settings`.
  - Client: `ChannelStatus() (ChannelInfo, error)` and `SetChannel(c string) error`.
  - CLI:
    - `sengu update channel` prints `channel: <value>`, then
      `development builds: available|not available (<reason>)`.
    - `sengu update channel releases|main` sets it.
    - Exit codes follow `sengu update auto`'s.

- [ ] **Step 1: Write the failing tests** in `channel_test.go`. Point
  `channelOEM` at `t.TempDir()`.
  - `TestLoadChannelDefaults`: a missing file, garbage YAML,
    `channel: beta` and an unreadable file all give `ChannelReleases`.
  - `TestChannelRoundTrip`: save `main`, then load gives `main`. The file
    parses as YAML with `sengu_channel.channel: main` and has mode 0600.
  - `TestChannelRefusal`: TrustedBoot, the agent flavor and an unmanaged
    daemon each refuse with their sentence. Server and sway allow, and so
    does a vm-GPU desktop.
  - `TestSetChannelRunsCheck`: on a daemon with the fake backend and fake
    GitHub that the existing tests use, `SetChannel(main)` leaves
    `Channel()==main` and the state set by one Check.
  - `TestSetChannelPolkit`: over the private bus that the existing
    `dbus_test.go` sets up, a caller without the settings action gets
    `NotAuthorized` and the file is unchanged.
  - `TestChannelCLI`: run `run([]string{"update","channel"}, …)` against
    the fake client. It prints the two lines, and `update channel nightly`
    exits with the usage code.
- [ ] **Step 2: Run** `go test ./cmd/sengu/ -run 'Channel' -v`. Expected: FAIL.
- [ ] **Step 3: Implement** the Interfaces block. The daemon loads the
  channel in `NewDaemon`, after the release file.
- [ ] **Step 4: Run** `go test ./cmd/sengu/...` and `go vet ./cmd/sengu/`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(update): keep an update channel and set it over the bus`.

### Task 3: Check, trust, return and a vanished digest on each channel

**Files:**
- Modify: `cmd/sengu/daemon.go` (`Check`, `Status`, `statusLocked`, `apply`), `cmd/sengu/policy.go` (`Classify`), `cmd/sengu/dbus.go` (the Status a{sv}), `cmd/sengu/main.go` (`cmdStatus` prints)
- Test: `cmd/sengu/channel_check_test.go`, `cmd/sengu/policy_test.go`

**Interfaces:**
- Consumes: Tasks 1 and 2.
- Produces:
  - `Status.Channel string`.
  - `Status.ReturnTo string`: the latest release tag, set only on
    Releases when the installed VERSION is a stamp.
  - `Status.MainMissing bool`: on Main, the `-main` tag does not resolve.
  - On Main, `Status.Latest` holds the remote stamp.
  - The Status a{sv} gains `channel`, `return_to` and `main_missing`.
  - `ErrMainMoved = errors.New("A newer development build was published. Check again.")`
  - `func (d *Daemon) mainLatest(ctx context.Context) (ImageInfo, string, error)`:
    resolves `rel.MainImage()` and returns the info and the stamp label.
    `ErrManifestUnknown` or a 404 means "missing", not an error.

- [ ] **Step 1: Write the failing tests.** Use a fake registry, an
  `httptest` server like `registry_test.go`'s, with `SENGU_UPDATE_*`
  overrides as the existing tests set them.
  - `TestCheckMainUpdateAvailable`: installed `main-5-…`, remote
    `main-7-…`. The state is update-available and `Latest` is the remote
    stamp.
  - `TestCheckMainUpToDate`: remote run 5 or 4. Up-to-date.
  - `TestCheckMainFromRelease`: installed `v0.4.0` on Main, remote
    `main-3-…`. Update available, even though the run is small.
  - `TestCheckMainMissingTag`: the registry gives 404. Up-to-date, with
    `MainMissing` true and no error state.
  - `TestCheckReleasesOnMainBuild`: installed `main-9-…` on Releases, with
    published releases v0.4.0 and v0.3.0. The state is up-to-date, not
    update-available, and `ReturnTo` is `v0.4.0`.
  - `TestClassifyMainTrust`, table-driven:
    - trusted only for `ghcr.io/kairos-io/sengu:sway-main` on a sway
      system on Main, with flavor label sway and a stamp version label;
    - not trusted (`ErrNotRelease`, or `ErrNotSengu` where the labels
      fail) for: the channel releases; `cosmic-main` on sway; another
      repository; `sway-main@sha256:…`; a uki label; version label
      `v0.4.0`;
    - the agent and edition refusals still win.
  - `TestApplyMainMovedDigest`: Apply with the old digest after the fake
    registry has moved the tag. It returns an error that `errors.Is`
    `ErrMainMoved`, starts no install, and a Check ran afterwards.
  - `TestReleaseListsNeverShowMain`: the `Releases()` and
    `FetchReleases` output, against a fake GitHub where a release named
    `main` exists as a prerelease, has no stamp and no `-main` tag.
- [ ] **Step 2: Run** `go test ./cmd/sengu/ -run 'Main|ReturnTo|Classify' -v`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - **Check:** keeps the Releases path as it is. On Main it calls
    `mainLatest` instead of `fetchReleases` for the state. It still
    fetches releases for `ReturnTo` only on Releases.
  - **Classify:** add a branch after the agent, edition and uki
    refusals, and before the "trusted by name" block. It needs the
    channel: pass it in through a new field `Release.Channel` set by the
    daemon, or a new parameter. Use a parameter, and update the callers.
  - **apply:** when the reference is the main tag and the resolved
    digest differs from the reviewed one, or the pull reports not found,
    return `ErrMainMoved` and run `d.Check` in a goroutine.
- [ ] **Step 4: Run** `go test ./cmd/sengu/...`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(update): follow the -main image on the Main channel`.

### Task 4: Automatic updates and the hold on Main

**Files:**
- Modify: `cmd/sengu/autoupdate.go` (`heldVersion`, `holdVersion`, `releaseHold`, `autoDecide`, `autoRefusal`), `cmd/sengu/daemon.go` (`RebootPrevious`'s hold call, if it checks `strictTag`)
- Test: `cmd/sengu/autoupdate_test.go`

**Interfaces:**
- Consumes: Tasks 1-3 (`Status.Channel`, `Status.MainMissing`, `MainNewer`, `ErrMainMoved`).
- Produces:
  - `heldVersion()` returns a tag or a stamp.
  - `holdBlocks(held, candidate string) bool`: same kind only; a tag
    blocks tags ≤ it, a stamp blocks stamps whose run is ≤ its run.
  - `holdVersion(v)` accepts both kinds.

- [ ] **Step 1: Write the failing tests** in `autoupdate_test.go`, using
  its fakes:
  - `TestAutoMainInstalls`: Main, installed `main-5-…`, remote `main-6-…`.
    `autoStarted` with Version as the stamp.
  - `TestAutoMainMissingIsUpToDate`: the tag is missing, so `autoUpToDate`.
  - `TestAutoNeverReturnsToReleases`: Releases, installed `main-9-…`,
    release v0.4.0. `autoUpToDate`, nothing applied.
  - `TestHoldKinds`, table:
    - held `main-6` blocks `main-6` and `main-5` but not `main-7`;
    - held `main-6` does not block `v0.5.0`;
    - held `v0.4.0` does not block `main-1`;
    - an old hold file containing `v0.3.0` still works.
  - `TestPassiveBootHoldsStamp`: passive marker, with history newest-first
    `main-8-…` installed, then `v0.4.0`. The hold becomes `main-8-…`.
  - `TestPassiveBootAfterReturn`: history newest-first `v0.4.0`, then
    `main-8-…`, with the running system `main-8-…` on a passive boot.
    The hold is `v0.4.0`.
  - `TestAutoMainMoved`: apply returns `ErrMainMoved`. The run records
    `skipped` with that sentence, not `failed`.
- [ ] **Step 2: Run** `go test ./cmd/sengu/ -run 'Auto|Hold|Passive' -v`. Expected: FAIL.
- [ ] **Step 3: Implement.** `autoDecide` branches on the channel after
  the Check:
  - **Main:** `MainNewer(st.Latest, rel.Version)`, or the installed
    version is a release and a stamp exists. Ref `rel.MainImage()`.
  - **Releases:** as today, and a stamp installed means up-to-date.
  - **The passive-boot "newer" test:** compare by kind. Hold the newest
    install of the history whatever its kind, when it differs from the
    running VERSION.
  - **`autoRefusal` on Main:** require a trusted main verdict of this
    flavor whose stamp is newer by run.
- [ ] **Step 4: Run** `go test ./cmd/sengu/...`. Expected: PASS.
- [ ] **Step 5: Commit**: `feat(update): automatic updates and the hold on the Main channel`.

### Task 5: CI publishes `<flavor>-main`

**Files:**
- Create: `scripts/publish-main.sh`, `test/update/check-publish-main.sh`
- Modify: `.github/workflows/desktop-images.yml` (`image` job: the VERSION
  for main pushes, and the publish step after the last check step),
  `.github/workflows/ci.yml` (run `test/update/check-publish-main.sh --repo`)

**Interfaces:**
- Consumes: Task 1's stamp format; `scripts/push-image.sh`, which prints
  the digest.
- Produces:
  - `scripts/publish-main.sh IMAGE_REPO FLAVOR LOCAL_IMAGE STAMP`. In order:
    1. Read the current `<flavor>-main` digest and its version label with
       `docker buildx imagetools inspect`. Missing means none.
    2. If that label's run is greater than STAMP's run, print
       `skip: <current> is newer` to stdout and the step summary, then
       exit 0.
    3. Tag LOCAL_IMAGE as `<repo>:<flavor>-main` and push it with
       `scripts/push-image.sh`.
    4. If the old digest exists, differs from the new one and no other
       tag in the package points at it, delete that package version with
       `gh api -X DELETE /orgs/kairos-io/packages/container/sengu/versions/<id>`.
       Find `<id>` by listing versions and matching `name == <digest>`.
       Check the `metadata.container.tags` of that version is empty after
       the push.
    5. A failed delete prints `::warning::` and exits 0.
  - `DRY_RUN=1` with `PUBLISH_MAIN_FAKE_DIR` replaces docker, gh and
    push-image with shell functions that read and write files in that
    directory. This is the test seam.
- In `desktop-images.yml`, only when
  `github.event_name == 'push' && github.ref == 'refs/heads/main'`:
  - A step before the build sets
    `VERSION=main-${{ github.run_number }}-$(date -u +%Y%m%d)-${GITHUB_SHA::7}`.
    It is passed to `make … image`, with `KAIROS_VERSION` if Task 1 added
    it.
  - The publish step comes after every check step, with
    `if: success() && steps.prebuilt.outputs.skip != 'true'`.
  - The job's `permissions` gains what the delete needs:
    `packages: write` (already there). If GHCR refuses with that, the
    script warns.
  - For desktops the matrix `gpu` is `full` only.

- [ ] **Step 1: Write the failing test** `test/update/check-publish-main.sh`
  (`--repo` mode, bash, `set -euo pipefail`, the PASS/FAIL style of
  `test/live/test-live-stage.sh`). Cases, through the fakes:
  - no current tag: it pushes and deletes nothing;
  - current `main-5`, new `main-6`: it pushes and deletes the old digest;
  - current `main-7`, new `main-6`: it skips, with no push and no delete;
  - an old digest still carrying another tag: no delete;
  - a failed delete: exit 0 with a `::warning::`;
  - a malformed STAMP: exit 2 with the usage message;
  - the workflow: `grep` that the publish step's `if:` names `push` and
    `refs/heads/main`, and that it comes after the last `Check` step.
- [ ] **Step 2: Run** `test/update/check-publish-main.sh --repo`. Expected: FAIL (no script).
- [ ] **Step 3: Implement** the script and the workflow edits.
  `shellcheck scripts/publish-main.sh test/update/check-publish-main.sh`
  must be clean.
- [ ] **Step 4: Run** the check, and
  `python3 -c 'import yaml,sys;yaml.safe_load(open(".github/workflows/desktop-images.yml"))'`.
  Expected: PASS.
- [ ] **Step 5: Commit**: `ci: publish each flavor's main build as <flavor>-main`.

### Task 6: Sengu System: Developer options, the Channel row and both dialogs

**Files:**
- Modify: `cmd/sengu-system/page_other.go` (`aboutPage`), `cmd/sengu-system/page_updates.go`, `cmd/sengu-system/bus.go` (the `Daemon` interface: `ChannelStatus`, `SetChannel`; Status keys)
- Create: `cmd/sengu-system/devopts.go` (the per-user setting), `cmd/sengu-system/page_updates_channel_test.go`, `cmd/sengu-system/page_updates_channel_screenshot_test.go`, goldens `testdata/updates-channel-*.png`
- Modify: the fake daemon used by the existing page tests

**Interfaces:**
- Consumes: the D-Bus methods and Status keys of Tasks 2 and 3.
- Produces:
  - Per user: `$XDG_CONFIG_HOME/sengu/system`, holding the line
    `developer=on` (no file means off).
  - `func loadDeveloperOptions() bool`
  - `func saveDeveloperOptions(on bool) error`

- [ ] **Step 1: Write the failing tests** (`page_updates_channel_test.go`):
  - `TestChannelRowHiddenByDefault`: Developer options off and channel
    releases, so no Channel row.
  - `TestChannelRowShownOnMain`: channel main with Developer options off,
    so the row shows. On About, the switch shows on and disabled, with
    "Switch to Releases first."
  - `TestPickMainConfirms`: clicking Main opens the dialog with the
    spec's text. "Use development builds" calls `SetChannel("main")`;
    Cancel calls nothing.
  - `TestPickReleasesOnMainBuild`: with `installed_main` and
    `return_to=v0.4.0`, clicking Releases opens the return dialog naming
    v0.4.0. "Install v0.4.0" calls `SetChannel("releases")` then `Apply`
    for `ReleaseRef` v0.4.0; "Stay on development builds" calls nothing.
  - `TestReturnWithNoRelease`: with `return_to` empty, the click sets the
    channel, starts no install, and the page shows "No release is
    available to install right now."
  - `TestTrustedBootHidesPicker`: `available=false` with the Trusted Boot
    reason. No row, and the About switch line shows the reason.
  - `TestMainStatusLine`: Latest and Installed stamps show
    "Sengu main-5-20261210-3f01840 · development build", and
    `main_missing` shows "No development build is published yet".
  - Goldens, rewritten with
    `go test -tags nox11,novulkan -run TestChannelScreenshots ./cmd/sengu-system/ -update`:
    `updates-channel-main.png`, `updates-channel-return-dialog.png`,
    `about-developer-options.png`.
- [ ] **Step 2: Run** the tests in the CI way (Docker if the host cannot
  build Gio). Expected: FAIL.
- [ ] **Step 3: Implement.**
  - The Channel row is the existing two-way choice widget of the page,
    the one the boot menu or auto rows use; reuse the pattern, do not
    add a new widget.
  - The dialogs use the page's existing confirmation dialog helper.
  - Polkit errors show as the other settings rows show them.
- [ ] **Step 4: i18n.** Run `go run ./tools/i18n update`, translate the new
  strings in `it.po` and `es.po`, then run `go run ./tools/i18n check`.
  Expected: clean.
- [ ] **Step 5: Run** the package tests and the goldens. Expected: PASS.
  Review the three PNGs by eye.
- [ ] **Step 6: Commit**: `feat(system): developer options and the update channel picker`.

### Task 7: Tray text, docs and the user guide

**Files:**
- Modify: `cmd/sengu/tray.go` (the update-available line names a stamp as "development build <stamp>"; test in `tray_test.go`), `AGENTS.md`, `site/guide/updates.md`, `pkg/i18n/po/sengu-tray/*.po`

**Interfaces:**
- Consumes: Status.Channel and Status.Latest.

- [ ] **Step 1: Write the failing test** `TestTrayMainUpdateLine`: Status
  with Channel main and Latest as a stamp gives the line
  "Development build main-6-20261210-3f01840 is available".
- [ ] **Step 2: Run, implement, run.** `go test ./cmd/sengu/ -run Tray`. Expected: PASS.
- [ ] **Step 3: Docs.**
  - AGENTS.md: a new table row **Update channel** after "Automatic
    updates". It covers:
    - the file and its key;
    - the bus methods, the CLI and the refusals;
    - the stamp and its order;
    - trust;
    - the return to Releases;
    - the hold kinds;
    - the CI publish (`scripts/publish-main.sh`, what it deletes, and
      what was found about GHCR delete permission);
    - Developer options;
    - the tests;
    - the spec path.

    Keep it in the same register as the other rows.
  - `site/guide/updates.md`: a "Development builds" section saying how to
    turn on Developer options, pick Main, and go back, with the UI labels
    in bold.
  - Run `python3 site/build.py` and `python3 site/check.py`, and the i18n
    tool again.
- [ ] **Step 4: Commit**: `docs(update): the Main channel in AGENTS.md and the user guide`.
