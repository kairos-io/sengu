package isorelease

import (
	"testing"
	"time"
)

// The tags release.yml pushes; Sengu System computes the same ones.
func TestLineTag(t *testing.T) {
	for _, c := range []struct{ flavor, line, want string }{
		{"sway", GPUFull, "sway-v1.0.0"},
		{"sway", GPUVM, "sway-v1.0.0"},
		{"cosmic", LineUKI, "cosmic-uki-v1.0.0"},
		{FlavorServer, GPUVM, "server-v1.0.0"},
		{FlavorServer, LineUKI, "server-uki-v1.0.0"},
		{FlavorAgent, LineUKI, "agent-v1.0.0"},
	} {
		if got := LineTag(c.flavor, c.line, "v1.0.0"); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.flavor, c.line, got, c.want)
		}
	}
}

// A desktop installed from a vm ISO (up to v0.3.3) upgrades to the full
// image; only the agent stays on the vm line.
func TestLine(t *testing.T) {
	for _, c := range []struct {
		rel  Release
		want string
	}{
		{Release{Flavor: "sway", GPU: GPUVM}, GPUFull},
		{Release{Flavor: "sway", GPU: GPUFull}, GPUFull},
		{Release{Flavor: "sway"}, GPUFull},
		{Release{Flavor: FlavorServer, GPU: GPUFull}, GPUFull},
		{Release{Flavor: FlavorAgent, GPU: GPUVM}, GPUVM},
		{Release{Flavor: "niri", GPU: GPUVM, TrustedBoot: true}, LineUKI},
	} {
		if got, want := c.rel.Image(), c.want; c.rel.GPU == GPUVM && !c.rel.TrustedBoot {
			if got != GPUVM {
				t.Errorf("%+v: Image %q, want vm", c.rel, got)
			}
		} else if got != want {
			t.Errorf("%+v: Image %q, want %q", c.rel, got, want)
		}
		if got := c.rel.Line(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.rel, got, c.want)
		}
		if c.rel.Flavor == "sway" && c.rel.ImageRepo == "" {
			r := c.rel
			r.ImageRepo = "ghcr.io/kairos-io/sengu"
			if got := r.ImageFor("v1.0.0"); got != "ghcr.io/kairos-io/sengu:sway-v1.0.0" {
				t.Errorf("%+v: ImageFor %q", c.rel, got)
			}
		}
	}
}

func TestIsTag(t *testing.T) {
	for s, want := range map[string]bool{"v1.2.3": true, "v1.2.3-rc1": true, "1.2.3": true, "latest": false, "v1.2": false} {
		if IsTag(s) != want {
			t.Errorf("IsTag(%q) = %v", s, !want)
		}
	}
}

func TestMainStamp(t *testing.T) {
	got := MainStamp(1234, time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC), "3f018407abc")
	if want := "main-1234-20261210-3f01840"; got != want {
		t.Errorf("MainStamp = %q, want %q", got, want)
	}
}

func TestIsMainBuild(t *testing.T) {
	for _, s := range []string{"main-1234-20261210-3f01840", "main-1-20260101-abcdef0"} {
		if !IsMainBuild(s) {
			t.Errorf("IsMainBuild(%q) = false, want true", s)
		}
	}
	for _, s := range []string{
		"v0.1.0",
		"main",
		"main-01-20261210-3f01840",
		"main-12-2026121-3f01840",
		"main-12-20261210-3F01840",
		"main-12-20261210-3f0184",
		"",
	} {
		if IsMainBuild(s) {
			t.Errorf("IsMainBuild(%q) = true, want false", s)
		}
	}
}

func TestMainSHA(t *testing.T) {
	if sha, ok := MainSHA("main-152-20261210-3f01840"); !ok || sha != "3f01840" {
		t.Errorf("MainSHA = %q, %v; want 3f01840, true", sha, ok)
	}
	for _, v := range []string{"v0.1.0", "main-152-20261210-3F01840", "main-152-20261210-3f018401", ""} {
		if sha, ok := MainSHA(v); ok || sha != "" {
			t.Errorf("MainSHA(%q) = %q, %v; want no commit", v, sha, ok)
		}
	}
}

func TestMainRunAndNewer(t *testing.T) {
	const (
		ten  = "main-10-20261210-3f01840"
		nine = "main-9-20261209-abcdef0"
	)
	if run, ok := MainRun(ten); !ok || run != 10 {
		t.Errorf("MainRun(%q) = %d, %v; want 10, true", ten, run, ok)
	}
	if _, ok := MainRun("v0.1.0"); ok {
		t.Error("MainRun(v0.1.0) parsed")
	}
	if !MainNewer(ten, nine) {
		t.Errorf("MainNewer(%q, %q) = false", ten, nine)
	}
	if MainNewer(nine, ten) {
		t.Errorf("MainNewer(%q, %q) = true", nine, ten)
	}
	if MainNewer(ten, "main-10-20261211-1234567") {
		t.Error("an equal run is newer")
	}
	for _, c := range [][2]string{{ten, "v0.1.0"}, {"v9.0.0", nine}, {"v0.2.0", "v0.1.0"}} {
		if MainNewer(c[0], c[1]) {
			t.Errorf("MainNewer(%q, %q) = true with a release tag", c[0], c[1])
		}
	}
	// The release ordering does not know stamps.
	if IsTag(ten) {
		t.Errorf("IsTag(%q) = true", ten)
	}
	if Newer(ten, "v0.1.0") {
		t.Errorf("Newer(%q, v0.1.0) = true", ten)
	}
}

func TestMainImage(t *testing.T) {
	r := Release{ImageRepo: "ghcr.io/kairos-io/sengu", Flavor: "niri"}
	if got, want := r.MainImage(), "ghcr.io/kairos-io/sengu:niri-main"; got != want {
		t.Errorf("MainImage = %q, want %q", got, want)
	}
	if got := MainTag("sway"); got != "sway-main" {
		t.Errorf("MainTag(sway) = %q", got)
	}
}
