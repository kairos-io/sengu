package switcher

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// A minimal Wayland wire-protocol codec: enough for the screencopy client
// (capture_wlr.go) and its fake compositor in the tests. A message is the
// object ID, then the size (header included) in the upper 16 bits and the
// opcode in the lower 16, then the arguments, each padded to 4 bytes; file
// descriptors travel beside the bytes as SCM_RIGHTS.

const (
	wlHeader  = 8
	wlMaxSize = 4096 // libwayland's limit for one message
	wlMaxFDs  = 28
)

// wlArgs builds one message's arguments.
type wlArgs struct {
	b  []byte
	fd int // -1: no fd
}

func newArgs() *wlArgs { return &wlArgs{fd: -1} }

func (a *wlArgs) u(v uint32) *wlArgs {
	a.b = binary.NativeEndian.AppendUint32(a.b, v)
	return a
}

func (a *wlArgs) i(v int32) *wlArgs { return a.u(uint32(v)) }

func (a *wlArgs) s(v string) *wlArgs {
	a.u(uint32(len(v) + 1))
	a.b = append(a.b, v...)
	a.b = append(a.b, 0)
	for len(a.b)%4 != 0 {
		a.b = append(a.b, 0)
	}
	return a
}

// withFD sends fd with the message (one fd argument per message here).
func (a *wlArgs) withFD(fd int) *wlArgs {
	a.fd = fd
	return a
}

// wlDec reads one message's arguments.
type wlDec struct {
	b   []byte
	err error
}

func (d *wlDec) u() uint32 {
	if len(d.b) < 4 {
		d.err = errors.New("wayland: short message")
		return 0
	}
	v := binary.NativeEndian.Uint32(d.b)
	d.b = d.b[4:]
	return v
}

func (d *wlDec) i() int32 { return int32(d.u()) }

func (d *wlDec) s() string {
	n := int(d.u())
	if d.err != nil || n == 0 {
		return ""
	}
	padded := (n + 3) &^ 3
	if n > len(d.b) || padded > len(d.b) {
		d.err = errors.New("wayland: short string")
		return ""
	}
	s := string(d.b[:n-1])
	d.b = d.b[padded:]
	return s
}

type wlMsg struct {
	obj uint32
	op  uint16
	arg wlDec
}

// wlWire is one end of a Wayland connection.
type wlWire struct {
	c   *net.UnixConn
	in  []byte
	fds []int // received, not yet taken
}

func (w *wlWire) send(obj uint32, op uint16, a *wlArgs) error {
	size := wlHeader + len(a.b)
	if size > wlMaxSize {
		return fmt.Errorf("wayland: message of %d bytes is too large", size)
	}
	msg := make([]byte, 0, size)
	msg = binary.NativeEndian.AppendUint32(msg, obj)
	msg = binary.NativeEndian.AppendUint32(msg, uint32(size)<<16|uint32(op))
	msg = append(msg, a.b...)
	var oob []byte
	if a.fd >= 0 {
		oob = unix.UnixRights(a.fd)
	}
	n, _, err := w.c.WriteMsgUnix(msg, oob, nil)
	if err == nil && n != len(msg) {
		err = errors.New("wayland: short write")
	}
	return err
}

// read returns the next message.
func (w *wlWire) read() (wlMsg, error) {
	for {
		if len(w.in) >= wlHeader {
			size := int(binary.NativeEndian.Uint32(w.in[4:]) >> 16)
			if size < wlHeader {
				return wlMsg{}, fmt.Errorf("wayland: bad message size %d", size)
			}
			if len(w.in) >= size {
				m := wlMsg{
					obj: binary.NativeEndian.Uint32(w.in),
					op:  uint16(binary.NativeEndian.Uint32(w.in[4:])),
					arg: wlDec{b: append([]byte(nil), w.in[wlHeader:size]...)},
				}
				w.in = w.in[size:]
				return m, nil
			}
		}
		buf := make([]byte, wlMaxSize)
		oob := make([]byte, unix.CmsgSpace(4*wlMaxFDs))
		n, oobn, _, _, err := w.c.ReadMsgUnix(buf, oob)
		if oobn > 0 {
			w.takeRights(oob[:oobn])
		}
		if err != nil {
			return wlMsg{}, err
		}
		if n == 0 {
			return wlMsg{}, errors.New("wayland: connection closed")
		}
		w.in = append(w.in, buf[:n]...)
	}
}

func (w *wlWire) takeRights(oob []byte) {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return
	}
	for _, m := range msgs {
		fds, err := unix.ParseUnixRights(&m)
		if err == nil {
			w.fds = append(w.fds, fds...)
		}
	}
}

// fd takes the oldest received fd, or -1.
func (w *wlWire) fd() int {
	if len(w.fds) == 0 {
		return -1
	}
	fd := w.fds[0]
	w.fds = w.fds[1:]
	return fd
}

// close closes the connection and any fd not taken.
func (w *wlWire) close() {
	for _, fd := range w.fds {
		unix.Close(fd)
	}
	w.fds = nil
	w.c.Close()
}
