package main

import (
	"image"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// pictureStore keeps the last picture of each window, in memory only:
// window pictures can show passwords, mail and messages, so they are never
// written to disk, and a picture goes when its window closes. Only the
// daemon's loop touches it.
type pictureStore struct {
	m map[string]switcher.Picture
}

func newPictureStore() *pictureStore {
	return &pictureStore{m: map[string]switcher.Picture{}}
}

// put stores p unless the store has a newer picture of that window. It
// reports whether p was kept.
func (s *pictureStore) put(p switcher.Picture) bool {
	if p.WindowID == "" || p.Img == nil {
		return false
	}
	if old, ok := s.m[p.WindowID]; ok && old.At.After(p.At) {
		return false
	}
	s.m[p.WindowID] = p
	return true
}

// keep drops the pictures of the windows not in ids.
func (s *pictureStore) keep(ids map[string]bool) {
	for id := range s.m {
		if !ids[id] {
			delete(s.m, id)
		}
	}
}

// forApps is the pictures of apps' windows, for one view.
func (s *pictureStore) forApps(apps []switcher.App) map[string]image.Image {
	out := map[string]image.Image{}
	for _, a := range apps {
		for _, w := range a.Windows {
			if p, ok := s.m[w.ID]; ok {
				out[w.ID] = p.Img
			}
		}
	}
	return out
}
