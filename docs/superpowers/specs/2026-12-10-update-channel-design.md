# Update channel: Releases or Main

Status: design, 2026-12-10.

## Intent

Developers and testers want to run what is on `main` on a real install,
updated the normal way, without building an ISO. Today the updater
installs only published GitHub releases. This adds a second update
channel, **Main**. It sits behind a **Developer options** switch, so
ordinary users never meet it.

Success: a tester turns on Developer options and picks Main. They then get
the latest green main build of their own desktop through the Updates page,
the tray and automatic updates, the same way they get releases. Back on
Releases, they are offered the latest release at once.

## Goals

- A **Developer options** switch on Sengu System's About page. With it
  on, the Updates page shows a **Channel** picker: **Releases** (the
  default) or **Main (development builds)**.
- On Main, "is there an update" means "is the `<flavor>-main` image newer
  than the build I run". Install, the tray, automatic updates and the
  rollback hold all work as they do for releases.
- CI publishes **one moving tag per flavor**, `ghcr.io/kairos-io/sengu:<flavor>-main`.
  It replaces the tag after each push to main whose image checks pass, and
  deletes the image the tag pointed at before.
- Each main image carries a build stamp. The Updates page shows the
  stamp, so a tester can tell exactly which commit they run.
- Switching from Main back to Releases offers to install the latest
  release right away, and says plainly that it goes back to an older
  build. This is the user's decision B.

## Non-goals

- No history of main builds: no per-commit tags, no separate repository,
  and no way to pin or install an older main build. The user's decision:
  main images "are not that important".
- No Main channel on Trusted Boot systems. A Trusted Boot system installs
  only signed UKI images, and only a release signs them.
- No Main channel for the agent: it has no update service.
- No pull-request builds on any channel.

## Anti-goals

- A main build must never appear on the Releases channel: not as an
  update, not in the release list, not through automatic updates.
- A user who never turns on Developer options must see no change.
- Main must never install an image from another repository or tag. The
  only image it trusts is `<IMAGE_REPO>:<own flavor>-main`.

## Constraints (from the code today)

- The installed identity is `/etc/sengu/release` (`pkg/isorelease`). The
  Dockerfile's `kairos` stage writes it, together with the OCI labels
  `io.kairos.sengu.{flavor,version,hadron-version,gpu,firmware}`. It
  writes `VERSION`, which is `v0.0.0` by default.
- The updater (`cmd/sengu`, the root daemon behind Sengu System and the
  tray):
  - lists releases from GitHub (`FetchReleases`);
  - compares with `isorelease.Newer` (semver);
  - trusts an image by name only when its tag maps to a published release
    (`Classify` in `policy.go`);
  - resolves images anonymously through `Resolve`, which already returns
    the labels.
- Automatic updates: `cmd/sengu/autoupdate.go`, with the setting in
  `/oem/96_sengu_autoupdate.yaml` and a daily timer. They install the
  newest release and never one the user rolled back from (the hold file).
- On a push to main, CI (`.github/workflows/desktop-images.yml`, job
  `image`) builds every desktop and the server on the full line and runs
  their image checks. Today it pushes only the build cache. A flavor whose
  prebuilt LLVM or COSMIC image is missing is skipped, not built. A
  running main run is never cancelled, but main runs do not queue: GitHub
  keeps one pending run per concurrency group, and a newer push cancels
  the pending one. So `<flavor>-main` moves at most once per long build,
  to the newest push, and run numbers skip.
- `VERSION` reaches kairos-init too (`--version` in the Dockerfile's
  `kairos` stage), which has only ever seen `v0.0.0` or a semver tag. The
  plan's first task is a spike: build and upgrade one image with a stamp.
  If kairos-init or kairos-agent refuses it, kairos-init gets
  `v0.0.0-main.<run>` and only Sengu's own files (release file, label,
  splash) carry the stamp. *(My call.)*
- `VERSION` is also used in two places: the splash file, which comes before
  kairos-init and so is in the initramfs, and the last stage. A
  per-commit value therefore rebuilds the stages from kairos-init on, a
  few minutes per flavor. Release builds already pay this.

## Approaches (the user picked 1)

1. **Build stamp on the image (picked).**
   - CI builds main images with a stamp in place of `v0.0.0`.
   - The updater resolves `<flavor>-main`, reads the stamp from the
     labels, and compares it with its own.
   - Nothing on GitHub changes, and the stamp is readable on screen.
2. **A rolling GitHub pre-release named "main".**
   - It would reuse the release-listing code.
   - It rewrites a GitHub release on every push, and it shows up among
     the releases.
3. **Compare digests.**
   - It needs no stamp.
   - A machine installed from an ISO does not know its own digest, and
     the page could not say which build it runs.

## Design

### The build stamp

- Format: `main-<run>-<YYYYMMDD>-<sha7>`, for example
  `main-1234-20261210-3f01840`. *(My call, after the builder check: a
  committer time can go backwards on main, because a commit made earlier
  can be pushed later.)*
  - `<run>` is the Desktop Images workflow's `github.run_number`. It grows
    by one on every run, in push order. Not every run publishes (a
    pending run is cancelled by a newer push), so published stamps skip
    numbers; they still only grow.
  - The date is the run's date, in UTC, for people to read.
  - The SHA is `github.sha` (the head of the push), first 7 characters.
- Order: compare `<run>` as a number. It is the only order key; the date
  and the SHA are for people. Two stamps never share a run number, so
  "different" always means "newer" or "older".
- Where it goes: `VERSION=<stamp>` in `/etc/sengu/release`, the
  `io.kairos.sengu.version` label and the splash, exactly where a release
  tag goes today. There is no separate field.
- The stamp is not a semver tag, so `isorelease.IsTag` stays false for it.
  Add helpers to `pkg/isorelease` that every comparison goes through:
  - `IsMainBuild(v)`: a matching pattern.
  - `MainBuildTime(v)`.

### CI: publishing `<flavor>-main`

The work goes in the `image` job of `desktop-images.yml`, and only on a
push to main (not on a pull request, a manual run or a fork).

- **Build:** with `VERSION=<stamp>`, computed from `github.sha` and its
  commit time.
- **Push** only after every check step of that flavor has passed. Each
  flavor is gated on its own checks: one flavor failing does not hold
  back the others.
  - Tag it `<IMAGE_REPO>:<flavor>-main` with `scripts/push-image.sh`.
- **Never move the tag backwards.** Before pushing, resolve the current
  `<flavor>-main` and read its stamp. If its run number is greater than
  this run's, skip the push and note it in the step summary. (A re-run of
  an old run keeps its old run number, so it cannot replace a newer build.)
  When the tag exists but its label is empty or not a stamp, the guard
  cannot decide, so the step fails with an error and pushes nothing: a
  label read wrong must never turn the guard off. The label is read from
  `imagetools inspect --format '{{json .Image}}'`, which gives the config
  itself for one image and a map keyed by platform (`linux/amd64`) for an
  index.
- **The published image is the checked image.** The stamped image the
  checks ran on is the one pushed; nothing is rebuilt after the checks.
  The cost is the rebuild from kairos-init on in every main run, a few
  minutes per flavor, with no throttling. *(My call.)*
- **Delete the image replaced.** After a successful push, delete the GHCR
  package version of the old digest, through the GitHub Packages API,
  only if:
  - it differs from the new digest, and
  - no other tag points at it.
  - When the old digest is an OCI index (an image pushed through the
    containerd store: the platform image and an attestation), GHCR lists
    each of its manifests as an untagged package version of its own and
    does not delete them with the index. So after the index, delete each
    of its manifests that has no tag and that the new index does not also
    list.
  - A failed delete is a warning, not a failure.
- **A skipped flavor** (no prebuilt image) publishes nothing and leaves
  the old `-main` image in place.
- **The images:** the four desktops and the server, full line only. No
  uki, no vm, no agent.
- **Signing:** none for now. Release images are cosign-signed, but the
  updater does not verify signatures. Trust comes from the repository and
  tag rule below.
- **Cache keys:** use `VERSION` only where it is used today (splash and
  last stage), so the earlier stages stay cached.

### The updater (`cmd/sengu`)

- **Where the channel is stored:** `/oem/97_sengu_channel.yaml`, the same
  pattern as the automatic-updates setting. It must survive a reboot and
  an upgrade.
  - Values: `releases` (the default; also used when the file is missing
    or unreadable, with a log line) or `main`.
  - Read it into the daemon at start and after each change.
- **Daemon API:** `Channel()` and `SetChannel(ch)`.
  - `SetChannel` needs the same authorization as the automatic-updates
    switch: polkit, an administrator.
  - It refuses `main` on Trusted Boot, the agent and an unmanaged system.
  - It triggers a Check.
  - Add matching D-Bus methods and a property, and
    `sengu update channel [releases|main]` in the CLI, plus
    `sengu update channel` with no argument to print the channel.
- **Check on Main:**
  - Resolve `<IMAGE_REPO>:<flavor>-main` and read the stamp from
    `io.kairos.sengu.version`.
  - Update available when the stamp is a main build and, if the installed
    `VERSION` is a main build too, its run number is greater. A
    release-installed system on Main is always offered the current main
    build. A held build is still shown on the page, as a held release is
    today; the hold only stops the automatic run.
  - A missing tag means "no development build published yet". That is a
    normal state, not an error.
- **Check on Releases:** as today. One addition:
  - if the installed `VERSION` is a main build, the latest release is
    offered as "Return to releases: install Sengu `<tag>`". It is not
    announced as an update.
  - Automatic updates never install it. Returning is a decision the user
    makes in the UI or the CLI.
- **Trust (`Classify`):** an image is trusted by name on Main when all of
  these hold:
  - the system's channel is `main`;
  - the reference is exactly `<rel.ImageRepo>:<rel.Flavor>-main`, by tag
    with no digest in the reference;
  - its flavor label equals the system's flavor;
  - its version label is a main build;
  - it is not a uki image.

  It installs the digest that `Apply` resolved, as for releases. On the
  Releases channel the `-main` tag is never trusted by name, so it stays
  behind advanced mode as today. In `Classify` the Main branch comes after
  the agent, edition and uki refusals and before the release-name rule.
  The release listings come from GitHub Releases, so `-main` never appears
  in them; a test pins that.
- **Which systems may choose Main:** every managed desktop and the server.
  This includes a desktop installed from a vm ISO that has not upgraded
  yet: like a release upgrade, Main moves it to the full line. Refused:
  Trusted Boot, the agent and an unmanaged system. The server has the CLI
  only. *(My call.)*
- **An image gone before Apply:** CI deletes the replaced image at once. So
  when `Apply` finds that `<flavor>-main` no longer resolves to the digest
  the user reviewed, or the pull fails with "not found", the job fails
  with "A newer development build was published. Check again." and the
  daemon runs a Check. Nothing installs an image the user did not review.
  *(My call.)* "Not found" is read only in kairos-agent's error and its
  last 3 output lines: an earlier "not found" followed by a failure after
  the swap (a hook) is a failed install, and the reboot-pending marker
  stays.
- **Automatic updates:** they follow the channel. On Main, the daily run
  installs a newer main build under the same guards as today: battery,
  metered network, live media, rollback and recovery boots, and the hold.
  The hold file stays one file with one value, a release tag or a stamp.
  It is compared only with values of its own kind: a held stamp blocks
  that build and older main builds, a held tag that release and older
  releases, and a value of the other kind is ignored. A rollback or a
  passive boot holds the version it left, of whichever kind. Old hold
  files (a tag) keep working unchanged. *(My call.)*
- **History and `/etc/sengu/release`:** the install history records the
  stamp like a tag. After an upgrade to a main build, the running
  system's `VERSION` is the stamp. Nothing else changes.

### Sengu System

- **About page:** a **Developer options** switch at the bottom, off by
  default.
  - Turning it on only reveals the channel picker on the Updates page.
    It needs no password and changes nothing on the system.
  - It is stored per user, in Sengu System's own settings.
  - While the channel is Main, the switch cannot be turned off: it shows
    on and greyed, with the line "Switch to Releases first." A Main
    system therefore always shows its channel.
- **Updates page:**
  - When Developer options is on, or the channel is Main, a **Channel**
    row comes first. It is a two-way choice: Releases, or Main
    (development builds).
  - Picking Main asks for confirmation, then for the administrator
    password (polkit), then checks:

    > Development builds come from every change to Sengu's main branch.
    > They are not tested like releases and may break. You can return to
    > releases at any time.
    > [Cancel] [Use development builds]

  - On Main, the current line reads "Sengu `<stamp>` · development
    build". When a newer stamp is published, the update offer shows the
    new stamp and its install button. Nothing installs on its own unless
    automatic updates are on.
  - Picking Releases while on a main build asks:

    > Return to releases? This installs Sengu `<latest tag>`, which is
    > older than the development build you run now. Your files and
    > settings stay.
    > [Stay on development builds] [Install `<tag>`]

    - Confirming sets the channel and starts the install.
    - Cancelling leaves the channel on Main.
    - With no release to install (none published, or offline), the
      channel switches anyway and the page says so.
  - On Trusted Boot, the picker is not shown at all, even with Developer
    options on. The About page's switch shows the line "Development
    builds are not available with Trusted Boot."

```
Updates
  Channel        ( Releases | •Main (development builds) )
  Sengu main-20261210.1530-3f01840 · development build
  A newer development build is ready: main-20261210.1712-9a1b2c3   [Install]
  Automatic updates                                                   [on]
```

- **Tray:** no new UI. It already shows "update available" from the
  daemon's state, and on Main the text names the stamp.

### Strings, docs and tests

- New strings go through i18n in their domains (`sengu-system`, `sengu`).
- Docs:
  - AGENTS.md: the Updates row, and a CI note in the Desktop Images
    description.
  - The user guide: a short "Development builds" section in the updates
    page of `site/guide`.
- Tests:
  - `pkg/isorelease`: stamp parsing and ordering.
  - `cmd/sengu`:
    - Check on each channel, including the missing tag, an equal stamp,
      an older remote, a held stamp, and Returning.
    - `Classify` trust: the exact tag only, wrong flavor, wrong repo,
      digest reference, uki, channel releases.
    - Automatic updates on Main.
    - `SetChannel` authorization and refusals.
    - The channel file: missing, bad value, round trip.
  - `cmd/sengu-system`: the switch, the picker's visibility rules and both
    dialogs, plus goldens for the Updates page on Main.
  - CI: a script test for the stamp and the publish gate (no backwards
    move, delete only the replaced digest), runnable with `--repo` like
    the other `test/*` checks.

## Left to the builder

- The names of the D-Bus method and property, of the per-user settings
  key, and of the step that computes the stamp.
- Where in `desktop-images.yml` the push and delete steps sit, provided
  they run after every check step.
- How the GHCR version is found for a digest, and whether `GITHUB_TOKEN`
  with `packages: write` may delete it. If it cannot, a failed delete
  stays a warning and the old image is left behind. Record what you
  found in AGENTS.md.
- The exact wording of secondary lines, within the strings above.
