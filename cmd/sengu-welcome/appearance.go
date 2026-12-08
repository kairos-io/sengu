package main

import "github.com/kairos-io/sengu/pkg/appearance"

// The appearance code lives in pkg/appearance, shared with the launcher;
// these are the names the welcome flow uses for it.
type (
	Runner  = appearance.Runner
	Process = appearance.Process
	Saved   = appearance.Saved
	Desktop = appearance.Desktop
)

type ExecRunner = appearance.ExecRunner

const (
	Sway   = appearance.Sway
	I3     = appearance.I3
	Cosmic = appearance.Cosmic
	Niri   = appearance.Niri

	SessionFile     = appearance.SessionFile
	gsettingsSchema = appearance.GsettingsSchema
)

var (
	ReadDesktop     = appearance.ReadDesktop
	SetColorScheme  = appearance.SetColorScheme
	SaveColorScheme = appearance.SaveColorScheme
	ReadColorScheme = appearance.ReadColorScheme
	DetachedCommand = appearance.DetachedCommand
	gsettings       = appearance.Gsettings
	cosmicKey       = appearance.CosmicKey
	writeCosmic     = appearance.WriteCosmic
)
