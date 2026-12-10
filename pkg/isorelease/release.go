// Package isorelease is what a Sengu system knows about its own release
// (/etc/sengu/release) and the release tags: the image line, the image
// tag of a flavor, line and release, and the order of release tags. The
// sengu command (cmd/sengu/) and Sengu System (cmd/sengu-system/) share it, so
// they compute the same image for the same release.
package isorelease

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultFile is written by the Dockerfile's kairos stage. It is the one
// place the installed system records which image line it upgrades along.
const DefaultFile = "/etc/sengu/release"

// Release is the identity of the running system.
type Release struct {
	Flavor        string // sway, i3, cosmic, niri, agent or server
	Version       string // the sengu release tag, e.g. v0.1.0
	HadronVersion string // the Hadron base release, e.g. v0.6.3
	ImageRepo     string // e.g. ghcr.io/kairos-io/sengu
	GitHubRepo    string // e.g. kairos-io/sengu
	// GPU is the image the system was built as: GPUFull or GPUVM. Releases
	// up to v0.0.7 wrote no GPU key. Line says which image it upgrades to.
	GPU string
	// TrustedBoot is set on a Trusted Boot (UKI) image, whose release file
	// says TRUSTED_BOOT=true. Images built before the key was written have
	// none and are not Trusted Boot.
	TrustedBoot bool
}

// The image lines. A desktop and the server are released in one line,
// <flavor>-<tag> (GPUFull: Mesa's hardware drivers and llvmpipe, and
// linux-firmware), for real machines and virtual machines alike. The agent
// is built as GPUVM (virtual GPUs and llvmpipe only, no firmware) and is
// released as agent-<tag>. Releases up to v0.3.3 also had a vm line for each
// desktop, <flavor>-vm-<tag>; a desktop installed from it now upgrades to
// <flavor>-<tag> (see Line).
const (
	GPUFull = "full"
	GPUVM   = "vm"
	// LineUKI is the Trusted Boot line, <flavor>-uki-<tag>: a container
	// that holds the signed UKI built from the full line's image. A Trusted
	// Boot system can only upgrade to it (kairos-agent refuses a source
	// without a UKI), and a GRUB system must never install it.
	LineUKI = "uki"
)

// The flavors that are not desktops. The agent appliance has one line and
// no update service; the server edition has no desktop and one image line
// besides Trusted Boot.
const (
	FlavorAgent  = "agent"
	FlavorServer = "server"
)

// Line is the image line this system upgrades along. Every desktop is on the
// full line, whatever its GPU key says: a desktop installed from a vm ISO
// (up to v0.3.3) or from v0.0.7 or earlier (no GPU key) upgrades to
// <flavor>-<tag>, which runs in a VM too, and its release file then says
// GPU=full. Only the agent is on the vm line. A Trusted Boot system is on
// the uki line whatever its GPU key says.
func (r Release) Line() string {
	if r.TrustedBoot {
		return LineUKI
	}
	if r.GPU == GPUVM && r.Flavor == FlavorAgent {
		return GPUVM
	}
	return GPUFull
}

// Image is the image line the running system was installed from: Line, but
// GPUVM for a desktop installed from a vm ISO that has not upgraded yet.
func (r Release) Image() string {
	if r.GPU == GPUVM && !r.TrustedBoot {
		return GPUVM
	}
	return r.Line()
}

// LineTag is the image tag release.yml pushes for a flavor, line and release.
// The uki line includes the server edition; the agent has no uki line. Every
// other line is <flavor>-<tag>.
func LineTag(flavor, line, tag string) string {
	if line == LineUKI && flavor != FlavorAgent {
		return flavor + "-" + LineUKI + "-" + tag
	}
	return flavor + "-" + tag
}

// ImageFor is the OCI reference release.yml pushes for a tag of this
// system's flavor and line.
func (r Release) ImageFor(tag string) string {
	return fmt.Sprintf("%s:%s", r.ImageRepo, LineTag(r.Flavor, r.Line(), tag))
}

// File is the release file to read: DefaultFile, or the test's
// SENGU_UPDATE_RELEASE_FILE.
func File() string {
	if p := os.Getenv("SENGU_UPDATE_RELEASE_FILE"); p != "" {
		return p
	}
	return DefaultFile
}

// Load reads a KEY=value file. Values may be quoted. Every key the
// upgrade path needs must be present: a half-written file would otherwise make
// sengu-update pull an image reference like ":-v1.0.0".
func Load(path string) (Release, error) {
	kv, err := ReadKV(path)
	if err != nil {
		return Release{}, err
	}

	r := Release{
		Flavor:        kv["FLAVOR"],
		Version:       kv["VERSION"],
		HadronVersion: kv["HADRON_VERSION"],
		ImageRepo:     kv["IMAGE_REPO"],
		GitHubRepo:    kv["GITHUB_REPO"],
		GPU:           kv["GPU"],
	}
	switch r.GPU {
	case "", GPUFull, GPUVM:
	default:
		return Release{}, fmt.Errorf("%s: GPU is %q, want %s or %s", path, r.GPU, GPUFull, GPUVM)
	}
	// A wrong value must not guess a line: on a Trusted Boot system a
	// normal image would be offered, which kairos-agent cannot install.
	switch tb := kv["TRUSTED_BOOT"]; tb {
	case "", "false":
	case "true":
		r.TrustedBoot = true
	default:
		return Release{}, fmt.Errorf("%s: TRUSTED_BOOT is %q, want true or false", path, tb)
	}
	for name, v := range map[string]string{
		"FLAVOR": r.Flavor, "VERSION": r.Version,
		"IMAGE_REPO": r.ImageRepo, "GITHUB_REPO": r.GitHubRepo,
	} {
		if v == "" {
			return Release{}, fmt.Errorf("%s: %s is not set", path, name)
		}
	}
	return r, nil
}

// ReadKV reads a KEY=value file, the format of /etc/sengu/release
// and /etc/sengu/session. Blank lines and # comments are skipped;
// values may be quoted.
func ReadKV(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	kv := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		kv[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return kv, sc.Err()
}

// semver is the subset of semantic versioning release tags use: vMAJOR.MINOR.PATCH
// with an optional -prerelease. Build metadata is ignored.
type semver struct {
	major, minor, patch int
	pre                 string
}

func parseSemver(s string) (semver, bool) {
	s = strings.TrimPrefix(s, "v")
	s, _, _ = strings.Cut(s, "+")
	core, pre, _ := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return semver{}, false
		}
		n[i] = v
	}
	return semver{n[0], n[1], n[2], pre}, true
}

// IsTag says whether s is a release tag like v1.2.3 (or v1.2.3-rc1).
func IsTag(s string) bool {
	_, ok := parseSemver(s)
	return ok
}

// Newer reports whether candidate is a later release than current. A current
// version that does not parse (a dev build) is always older than a real
// release, so a dev box is offered the latest one.
func Newer(candidate, current string) bool {
	c, ok := parseSemver(candidate)
	if !ok {
		return false
	}
	cur, ok := parseSemver(current)
	if !ok {
		return true
	}
	if c.major != cur.major {
		return c.major > cur.major
	}
	if c.minor != cur.minor {
		return c.minor > cur.minor
	}
	if c.patch != cur.patch {
		return c.patch > cur.patch
	}
	// Same core: a release beats its own prereleases.
	switch {
	case c.pre == cur.pre:
		return false
	case c.pre == "":
		return true
	case cur.pre == "":
		return false
	default:
		return c.pre > cur.pre
	}
}

// MainTagSuffix ends the tag of the Main channel's image: CI pushes the
// newest build of main for each flavor as <flavor>-main.
const MainTagSuffix = "main"

// mainStamp is the one parser of a main build's stamp:
// main-<CI run>-<UTC date YYYYMMDD>-<7-hex commit>. The run has no leading
// zero, so two stamps that differ only in zeros never exist.
var mainStamp = regexp.MustCompile(`^main-([1-9][0-9]*)-([0-9]{8})-([0-9a-f]{7})$`)

// MainStamp is the VERSION CI stamps on a build of main: the run number
// orders the builds, the date and the commit are for people.
func MainStamp(run int, date time.Time, sha string) string {
	if len(sha) > 7 {
		sha = sha[:7]
	}
	return fmt.Sprintf("main-%d-%s-%s", run, date.UTC().Format("20060102"), sha)
}

// IsMainBuild says whether v is the stamp of a main build. A main build is
// never a release tag: IsTag and Newer do not parse it.
func IsMainBuild(v string) bool {
	return mainStamp.MatchString(v)
}

// MainRun is the CI run number of a main build's stamp.
func MainRun(v string) (int, bool) {
	m := mainStamp.FindStringSubmatch(v)
	if m == nil {
		return 0, false
	}
	run, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	return run, true
}

// MainSHA is the 7-hex commit of a main build's stamp.
func MainSHA(v string) (string, bool) {
	m := mainStamp.FindStringSubmatch(v)
	if m == nil {
		return "", false
	}
	return m[3], true
}

// MainNewer reports whether candidate is a later main build than current:
// both must be main builds, and the candidate's run must be greater.
func MainNewer(candidate, current string) bool {
	c, ok := MainRun(candidate)
	if !ok {
		return false
	}
	cur, ok := MainRun(current)
	if !ok {
		return false
	}
	return c > cur
}

// MainTag is the image tag of a flavor's newest main build.
func MainTag(flavor string) string {
	return flavor + "-" + MainTagSuffix
}

// MainImage is the OCI reference of this system's flavor on the Main channel.
func (r Release) MainImage() string {
	return r.ImageRepo + ":" + MainTag(r.Flavor)
}
