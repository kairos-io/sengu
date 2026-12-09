package main

import (
	"image"
	"testing"
)

// The window is centred once, when a frame shows the size it was asked
// for: not before (i3 has not applied the resize), and not again.
func TestRecentring(t *testing.T) {
	var r recentring
	big, fit := image.Pt(900, 700), image.Pt(510, 426)
	if r.applied(big) {
		t.Error("centred with no resize asked for")
	}
	r.asked(image.Point{}) // no resize: nothing pending
	if r.applied(fit) {
		t.Error("centred after an ask of no resize")
	}
	r.asked(fit)
	if r.applied(big) {
		t.Error("centred on a frame at the old size")
	}
	if !r.applied(fit) {
		t.Error("not centred on the frame at the new size")
	}
	if r.applied(fit) {
		t.Error("centred twice for one resize")
	}
	// A second resize before the first took effect: the last size counts.
	r.asked(fit)
	r.asked(image.Pt(600, 426))
	if r.applied(fit) || !r.applied(image.Pt(600, 426)) {
		t.Error("the last asked size must be the one waited for")
	}
}
