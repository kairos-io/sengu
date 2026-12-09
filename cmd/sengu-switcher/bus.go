package main

import (
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// The session-bus name the resident switcher owns. The desktop's Alt+Tab
// bindings run `sengu switcher next|previous|app-windows|hide`
// (cmd/sengu/switcher.go), which calls these methods.
const (
	busName  = "io.kairos.SenguSwitcher1"
	busPath  = dbus.ObjectPath("/io/kairos/SenguSwitcher1")
	busIface = "io.kairos.SenguSwitcher1"
)

const introspectXML = `<node>
  <interface name="` + busIface + `">
    <method name="Next"/>
    <method name="Previous"/>
    <method name="AppWindows"/>
    <method name="Hide"/>
  </interface>` + introspect.IntrospectDataString + `</node>`

// busObject is the exported object: each method posts to the daemon's
// loop and returns at once, so no bus handler touches the session.
type busObject struct{ d *daemon }

func (b busObject) Next() *dbus.Error {
	b.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	return nil
}

func (b busObject) Previous() *dbus.Error {
	b.d.post(msg{kind: msgBus, begin: switcher.BeginPrevious})
	return nil
}

func (b busObject) AppWindows() *dbus.Error {
	b.d.post(msg{kind: msgBus, begin: switcher.BeginAppWindows})
	return nil
}

func (b busObject) Hide() *dbus.Error {
	b.d.post(msg{kind: msgHide})
	return nil
}

// export puts the object on conn. It must run before claim: `sengu
// switcher` calls the method as soon as it sees the name owned.
func export(conn *dbus.Conn, d *daemon) error {
	if err := conn.Export(busObject{d}, busPath, busIface); err != nil {
		return err
	}
	return conn.Export(introspect.Introspectable(introspectXML), busPath, "org.freedesktop.DBus.Introspectable")
}

// claim asks for the bus name: owned is false when another switcher has
// it.
func claim(conn *dbus.Conn) (owned bool, err error) {
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return false, err
	}
	return reply == dbus.RequestNameReplyPrimaryOwner || reply == dbus.RequestNameReplyAlreadyOwner, nil
}
