package main

import (
	"errors"
	"testing"
)

const hex64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func policyRel() Release {
	return Release{Flavor: "sway", Version: "v0.0.3", ImageRepo: "ghcr.io/kairos-io/sengu", GitHubRepo: "kairos-io/sengu"}
}

func policyInfo(t *testing.T, ref string, labels map[string]string) ImageInfo {
	t.Helper()
	r, err := ParseRef(ref)
	if err != nil {
		t.Fatal(err)
	}
	return ImageInfo{Ref: r, Labels: labels}
}

func TestClassifyTrustedByName(t *testing.T) {
	rel := policyRel()
	info := policyInfo(t, rel.ImageRepo+":niri-v0.0.4", nil)
	v, err := Classify(info, rel, []Latest{{Tag: "v0.0.4"}}, ChannelReleases)
	want := Verdict{Flavor: "niri", Version: "v0.0.4", GPU: gpuFull, Trusted: true, Sengu: true}
	if err != nil || v != want {
		t.Fatalf("got %+v, %v; want %+v", v, err, want)
	}
}

func TestClassifyUnpublishedTagIsNotTrusted(t *testing.T) {
	rel := policyRel()
	info := policyInfo(t, rel.ImageRepo+":niri-v0.0.4", nil)
	if _, err := Classify(info, rel, []Latest{{Tag: "v0.0.3"}}, ChannelReleases); !errors.Is(err, ErrNotSengu) {
		t.Fatalf("got %v, want ErrNotSengu", err)
	}
}

func TestClassifyTrustedByNameRejectsLookalikes(t *testing.T) {
	rel := policyRel()
	pub := []Latest{{Tag: "v0.0.4"}, {Tag: "v0.0.4-rc1"}}
	for _, ref := range []string{
		rel.ImageRepo + ":foo-v0.0.4",         // not a desktop flavor
		rel.ImageRepo + ":niri-v0.0.4-rc1",    // prerelease
		rel.ImageRepo + ":niri-0.0.4",         // no v
		rel.ImageRepo + ":niri-vm-v0.0.4-rc1", // prerelease, vm line
		rel.ImageRepo + ":niri-gpu-v0.0.4",    // not a line
		rel.ImageRepo + ":vm-niri-v0.0.4",     // line first
		rel.ImageRepo + ":niri-vm-vm-v0.0.4",  // line twice
		"ghcr.io/evil/sengu:niri-v0.0.4",      // other repo
		rel.ImageRepo + "@sha256:" + hex64,    // digest only
	} {
		if _, err := Classify(policyInfo(t, ref, nil), rel, pub, ChannelReleases); !errors.Is(err, ErrNotSengu) {
			t.Errorf("%s: got %v, want ErrNotSengu", ref, err)
		}
	}
}

func TestClassifyLabelled(t *testing.T) {
	labels := map[string]string{labelFlavor: "sway", labelVersion: "v9.9.9"}
	info := policyInfo(t, "example.com/other/img:latest", labels)
	v, err := Classify(info, policyRel(), nil, ChannelReleases)
	want := Verdict{Flavor: "sway", Version: "v9.9.9", Sengu: true}
	if err != nil || v != want {
		t.Fatalf("got %+v, %v; want %+v", v, err, want)
	}
}

func TestClassifyLabelledNeedsFlavorAndVersion(t *testing.T) {
	for _, labels := range []map[string]string{
		{labelFlavor: "sway"},
		{labelVersion: "v1.0.0"},
		{labelFlavor: "bogus", labelVersion: "v1.0.0"},
	} {
		info := policyInfo(t, "example.com/other/img:latest", labels)
		if _, err := Classify(info, policyRel(), nil, ChannelReleases); !errors.Is(err, ErrNotSengu) {
			t.Errorf("%v: got %v, want ErrNotSengu", labels, err)
		}
	}
}

func TestClassifyRefusesAgent(t *testing.T) {
	rel := policyRel()
	byLabel := policyInfo(t, "example.com/other/img:latest", map[string]string{labelFlavor: "agent", labelVersion: "v1.0.0"})
	if _, err := Classify(byLabel, rel, nil, ChannelReleases); !errors.Is(err, ErrAgentImage) {
		t.Fatalf("label: got %v", err)
	}
	byTag := policyInfo(t, rel.ImageRepo+":agent-v0.0.5", nil)
	if _, err := Classify(byTag, rel, []Latest{{Tag: "v0.0.5"}}, ChannelReleases); !errors.Is(err, ErrAgentImage) {
		t.Fatalf("tag: got %v", err)
	}
}

func TestClassifyUnlabelledThirdParty(t *testing.T) {
	info := policyInfo(t, "example.com/other/img:latest", nil)
	if _, err := Classify(info, policyRel(), nil, ChannelReleases); !errors.Is(err, ErrNotSengu) {
		t.Fatalf("got %v, want ErrNotSengu", err)
	}
}

func TestReleaseRef(t *testing.T) {
	rel := policyRel()
	ref, err := ReleaseRef(rel, "niri", "v0.0.4")
	if err != nil || ref.Repo() != rel.ImageRepo || ref.Tag != "niri-v0.0.4" {
		t.Fatalf("got %+v, %v", ref, err)
	}
	if _, err := ReleaseRef(Release{}, "niri", "v0.0.4"); err == nil {
		t.Fatal("empty ImageRepo must fail")
	}
}

func TestClassifyTagPlusDigestIsNotTrustedByName(t *testing.T) {
	rel := policyRel()
	ref := rel.ImageRepo + ":niri-v0.0.4@sha256:" + hex64
	pub := []Latest{{Tag: "v0.0.4"}}
	if _, err := Classify(policyInfo(t, ref, nil), rel, pub, ChannelReleases); !errors.Is(err, ErrNotSengu) {
		t.Fatalf("got %v, want ErrNotSengu", err)
	}
	agent := map[string]string{labelFlavor: "agent", labelVersion: "v0.0.4"}
	if _, err := Classify(policyInfo(t, ref, agent), rel, pub, ChannelReleases); !errors.Is(err, ErrAgentImage) {
		t.Fatalf("got %v, want ErrAgentImage", err)
	}
	labelled := map[string]string{labelFlavor: "niri", labelVersion: "v0.0.4"}
	v, err := Classify(policyInfo(t, ref, labelled), rel, pub, ChannelReleases)
	if err != nil || v.Trusted || !v.Sengu {
		t.Fatalf("got %+v, %v; want labelled, untrusted", v, err)
	}
}

func TestClassifyVersionLabelMustBeStrict(t *testing.T) {
	for _, v := range []string{"latest", "v1.0", "v1.0.0-rc1", "1.0.0", "v01.0.0"} {
		info := policyInfo(t, "example.com/o/i:x", map[string]string{labelFlavor: "sway", labelVersion: v})
		if _, err := Classify(info, policyRel(), nil, ChannelReleases); !errors.Is(err, ErrNotSengu) {
			t.Errorf("%q: got %v, want ErrNotSengu", v, err)
		}
	}
}

// An image of the other line is a published release like any other: trusted
// by name, and its line reported so the CLI can warn, as for another flavor.
func TestClassifyLines(t *testing.T) {
	pub := []Latest{{Tag: "v0.0.4"}}
	for _, rel := range []Release{policyRel(), func() Release { r := policyRel(); r.GPU = gpuVM; return r }()} {
		for tag, line := range map[string]string{"niri-v0.0.4": gpuFull, "niri-vm-v0.0.4": gpuVM, "sway-vm-v0.0.4": gpuVM} {
			v, err := Classify(policyInfo(t, rel.ImageRepo+":"+tag, nil), rel, pub, ChannelReleases)
			if err != nil || !v.Trusted || v.GPU != line || v.Version != "v0.0.4" {
				t.Errorf("%s on a %s system: got %+v, %v; want trusted, line %s", tag, rel.Line(), v, err, line)
			}
		}
	}
	if _, err := Classify(policyInfo(t, policyRel().ImageRepo+":agent-vm-v0.0.4", nil), policyRel(), pub, ChannelReleases); !errors.Is(err, ErrAgentImage) {
		t.Errorf("agent-vm: got %v, want ErrAgentImage", err)
	}
}

func TestClassifyLabelledLine(t *testing.T) {
	for label, want := range map[string]string{"vm": gpuVM, "full": gpuFull, "": "", "bogus": ""} {
		labels := map[string]string{labelFlavor: "sway", labelVersion: "v1.0.0"}
		if label != "" {
			labels[labelGPU] = label
		}
		v, err := Classify(policyInfo(t, "example.com/o/i:x", labels), policyRel(), nil, ChannelReleases)
		if err != nil || v.GPU != want {
			t.Errorf("label %q: got %+v, %v; want GPU %q", label, v, err, want)
		}
	}
}

func TestLineRef(t *testing.T) {
	rel := policyRel()
	for line, tag := range map[string]string{gpuFull: "i3-v0.0.4", gpuVM: "i3-v0.0.4"} {
		ref, err := LineRef(rel, "i3", line, "v0.0.4")
		if err != nil || ref.Tag != tag {
			t.Errorf("%s: got %+v, %v; want tag %s", line, ref, err, tag)
		}
	}
}

// The server edition and the desktops never install each other's images,
// whether the image says so by its tag or by its label, and advanced mode
// cannot override it (the errors are neither ErrNotSengu nor ErrNotRelease).
func TestClassifyKeepsTheEditionsApart(t *testing.T) {
	desktop := policyRel()
	server := policyRel()
	server.Flavor = flavorServer
	pub := []Latest{{Tag: "v0.0.4"}}
	cases := []struct {
		name   string
		rel    Release
		ref    string
		labels map[string]string
		want   error
	}{
		{"server tag on a desktop", desktop, desktop.ImageRepo + ":server-v0.0.4", nil, ErrServerImage},
		{"server label on a desktop", desktop, "example.com/other/img:latest",
			map[string]string{labelFlavor: "server", labelVersion: "v0.0.4"}, ErrServerImage},
		{"desktop tag on a server", server, server.ImageRepo + ":sway-v0.0.4", nil, ErrDesktopImage},
		{"desktop vm tag on a server", server, server.ImageRepo + ":niri-vm-v0.0.4", nil, ErrDesktopImage},
		{"desktop label on a server", server, "example.com/other/img:latest",
			map[string]string{labelFlavor: "i3", labelVersion: "v0.0.4"}, ErrDesktopImage},
		{"server label under a desktop tag", server, server.ImageRepo + ":sway-v0.0.4",
			map[string]string{labelFlavor: "server", labelVersion: "v0.0.4"}, ErrDesktopImage},
	}
	for _, c := range cases {
		_, err := Classify(policyInfo(t, c.ref, c.labels), c.rel, pub, ChannelReleases)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
		if errors.Is(err, ErrNotSengu) || errors.Is(err, ErrNotRelease) {
			t.Errorf("%s: %v would be overridable", c.name, err)
		}
	}
}

func TestClassifyServerTrustsServerReleases(t *testing.T) {
	rel := policyRel()
	rel.Flavor = flavorServer
	pub := []Latest{{Tag: "v0.0.4"}}
	v, err := Classify(policyInfo(t, rel.ImageRepo+":server-v0.0.4", nil), rel, pub, ChannelReleases)
	want := Verdict{Flavor: flavorServer, Version: "v0.0.4", GPU: gpuFull, Trusted: true, Sengu: true}
	if err != nil || v != want {
		t.Fatalf("got %+v, %v; want %+v", v, err, want)
	}
	// There is no server vm line.
	if _, err := Classify(policyInfo(t, rel.ImageRepo+":server-vm-v0.0.4", nil), rel, pub, ChannelReleases); !errors.Is(err, ErrNotSengu) {
		t.Fatalf("server-vm tag: got %v, want ErrNotSengu", err)
	}
	// A labelled server image from elsewhere is Sengu, not trusted.
	v, err = Classify(policyInfo(t, "example.com/other/img:latest",
		map[string]string{labelFlavor: "server", labelVersion: "v0.0.5"}), rel, pub, ChannelReleases)
	if err != nil || v.Trusted || !v.Sengu || v.Flavor != flavorServer {
		t.Fatalf("labelled: got %+v, %v", v, err)
	}
	// Images from other repositories are not judged by their tag.
	if _, err := Classify(policyInfo(t, "example.com/other/img:sway-v0.0.4", nil), rel, pub, ChannelReleases); !errors.Is(err, ErrNotSengu) {
		t.Fatalf("other repo: got %v, want ErrNotSengu", err)
	}
}

// Images built before the rename to Sengu carry only the old labels.
func TestClassifyReadsTheLabelsFromBeforeTheRename(t *testing.T) {
	labels := map[string]string{"io.kairos.hadron-desktop.flavor": "sway", "io.kairos.hadron-desktop.version": "v9.9.9", "io.kairos.hadron-desktop.gpu": "vm"}
	v, err := Classify(policyInfo(t, "example.com/other/img:latest", labels), policyRel(), nil, ChannelReleases)
	want := Verdict{Flavor: "sway", Version: "v9.9.9", GPU: "vm", Sengu: true}
	if err != nil || v != want {
		t.Fatalf("got %+v, %v; want %+v", v, err, want)
	}
}

func TestClassifyRefusesAnOldAgentImage(t *testing.T) {
	labels := map[string]string{"io.kairos.hadron-desktop.flavor": "agent", "io.kairos.hadron-desktop.version": "v9.9.9"}
	if _, err := Classify(policyInfo(t, "example.com/other/img:latest", labels), policyRel(), nil, ChannelReleases); !errors.Is(err, ErrAgentImage) {
		t.Fatalf("err = %v, want ErrAgentImage", err)
	}
}

// The new label wins when an image carries both.
func TestClassifyPrefersTheNewLabel(t *testing.T) {
	labels := map[string]string{labelFlavor: "i3", "io.kairos.hadron-desktop.flavor": "sway", labelVersion: "v9.9.9"}
	v, err := Classify(policyInfo(t, "example.com/other/img:latest", labels), policyRel(), nil, ChannelReleases)
	if err != nil || v.Flavor != "i3" {
		t.Fatalf("got %+v, %v; want flavor i3", v, err)
	}
}

func TestClassifyMainTrust(t *testing.T) {
	rel := policyRel()
	main := rel.ImageRepo + ":sway-main"
	good := map[string]string{labelFlavor: "sway", labelVersion: "main-7-20261205-4a1b2c3"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range good {
			m[a] = b
		}
		m[k] = v
		return m
	}
	v, err := Classify(policyInfo(t, main, good), rel, nil, ChannelMain)
	want := Verdict{Flavor: "sway", Version: "main-7-20261205-4a1b2c3", GPU: gpuFull, Trusted: true, Sengu: true}
	if err != nil || v != want {
		t.Fatalf("trusted: %+v, %v", v, err)
	}
	for _, c := range []struct {
		name, ref string
		labels    map[string]string
		ch        Channel
	}{
		{"channel releases", main, good, ChannelReleases},
		{"another flavor's tag", rel.ImageRepo + ":cosmic-main", with(labelFlavor, "cosmic"), ChannelMain},
		{"another flavor's label", main, with(labelFlavor, "cosmic"), ChannelMain},
		{"another repository", "ghcr.io/someone/sengu:sway-main", good, ChannelMain},
		{"a digest in the reference", main + "@sha256:" + hex64, good, ChannelMain},
		{"a release version label", main, with(labelVersion, "v0.4.0"), ChannelMain},
		{"no version label", main, map[string]string{labelFlavor: "sway"}, ChannelMain},
	} {
		v, err := Classify(policyInfo(t, c.ref, c.labels), rel, []Latest{{Tag: "v0.4.0"}}, c.ch)
		if err == nil && v.Trusted {
			t.Errorf("%s: trusted %+v", c.name, v)
		}
		if err != nil && !errors.Is(err, ErrNotSengu) && !errors.Is(err, ErrNotRelease) {
			t.Errorf("%s: %v, want ErrNotSengu or an untrusted verdict", c.name, err)
		}
	}
	// The uki, agent and edition refusals still win.
	if _, err := Classify(policyInfo(t, main, with(labelTrustedBoot, "true")), rel, nil, ChannelMain); !errors.Is(err, ErrTrustedBootImage) {
		t.Errorf("uki label: %v", err)
	}
	if _, err := Classify(policyInfo(t, main, with(labelFlavor, "agent")), rel, nil, ChannelMain); !errors.Is(err, ErrAgentImage) {
		t.Errorf("agent label: %v", err)
	}
	if _, err := Classify(policyInfo(t, rel.ImageRepo+":agent-main", good), rel, nil, ChannelMain); !errors.Is(err, ErrAgentImage) {
		t.Errorf("agent tag: %v", err)
	}
	if _, err := Classify(policyInfo(t, rel.ImageRepo+":server-main", with(labelFlavor, "server")), rel, nil, ChannelMain); !errors.Is(err, ErrServerImage) {
		t.Errorf("server on a desktop: %v", err)
	}
	srv := rel
	srv.Flavor = flavorServer
	if _, err := Classify(policyInfo(t, main, good), srv, nil, ChannelMain); !errors.Is(err, ErrDesktopImage) {
		t.Errorf("desktop on a server: %v", err)
	}
	tb := rel
	tb.TrustedBoot = true
	if v, err := Classify(policyInfo(t, main, good), tb, nil, ChannelMain); err == nil && v.Trusted {
		t.Errorf("trusted on Trusted Boot: %+v", v)
	}
}
