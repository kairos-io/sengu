package appearance

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Saved is the appearance as it was before a preview.
type Saved struct {
	Dark bool

	keys  [][2]string // gsettings key and value; one that could not be read is left out
	ini   []byte      // GTK 3's settings.ini
	noIni bool        // there was no settings.ini
}

// SaveColorScheme records what SetColorScheme is about to change, so that
// Restore puts back those values and not only dark or light (a scheme of
// 'default', another GTK theme). On COSMIC that is the theme mode alone.
func SaveColorScheme(r Runner, home string, d Desktop) Saved {
	s := Saved{Dark: ReadColorScheme(r, home, d)}
	if d == Cosmic {
		return s
	}
	for _, k := range []string{"color-scheme", "gtk-theme"} {
		if out, err := Gsettings(r, "get", GsettingsSchema, k); err == nil {
			// The printed form ('default', with its quotes) is what set
			// parses back without loss.
			if v := strings.TrimSpace(string(out)); v != "" {
				s.keys = append(s.keys, [2]string{k, v})
			}
		}
	}
	b, err := os.ReadFile(gtkIni(home))
	s.ini, s.noIni = b, errors.Is(err, fs.ErrNotExist)
	return s
}

// Restore puts back what SaveColorScheme recorded.
func (s Saved) Restore(r Runner, home string, d Desktop) error {
	if d == Cosmic {
		return SetColorScheme(r, home, d, s.Dark)
	}
	var errs []error
	for _, kv := range s.keys {
		if _, err := Gsettings(r, "set", GsettingsSchema, kv[0], kv[1]); err != nil {
			errs = append(errs, fmt.Errorf("gsettings: %w", err))
		}
	}
	switch {
	case s.noIni:
		if err := os.Remove(gtkIni(home)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	case s.ini != nil:
		errs = append(errs, os.WriteFile(gtkIni(home), s.ini, 0o644))
	}
	return errors.Join(errs...)
}

func gtkIni(home string) string {
	return filepath.Join(home, ".config", "gtk-3.0", "settings.ini")
}
