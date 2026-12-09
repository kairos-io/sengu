package switcher

import (
	"context"
	"errors"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// A wlr-screencopy-unstable-v1 client, in pure Go over the Wayland wire
// protocol (wayland.go): sway 1.10 (wlroots 0.18) and niri 26.04 offer it.
// Each grab is one short connection: the registry, the outputs' names
// (wl_output v4), then per output a frame copied into a wl_shm buffer
// whose memory is a memfd, so the pixels never touch a file system.

const (
	wlShmARGB8888 = 0
	wlShmXRGB8888 = 1
	wlShmABGR8888 = 0x34324241
	wlShmXBGR8888 = 0x34324258
)

// Events and requests used, by interface.
const (
	wlDisplaySync        = 0
	wlDisplayGetRegistry = 1
	wlDisplayError       = 0

	wlRegistryBind   = 0
	wlRegistryGlobal = 0

	wlCallbackDone = 0

	wlOutputName = 4

	wlShmCreatePool        = 0
	wlShmPoolCreateBuffer  = 0
	scManagerCaptureOutput = 0

	scFrameCopy       = 0
	scFrameBuffer     = 0
	scFrameFlags      = 1
	scFrameReady      = 2
	scFrameFailed     = 3
	scFrameBufferDone = 6

	scFlagYInvert = 1
)

// WaylandScreencopy is a ScreenGrab through zwlr_screencopy_manager_v1 on
// the compositor at socket.
func WaylandScreencopy(socket string) ScreenGrab {
	return func(ctx context.Context, outputs []Output, use func(string, *Frame)) error {
		var d net.Dialer
		c, err := d.DialContext(ctx, "unix", socket)
		if err != nil {
			return err
		}
		sc := &screencopy{w: &wlWire{c: c.(*net.UnixConn)}, next: 2}
		defer sc.w.close()
		if dl, ok := ctx.Deadline(); ok {
			_ = c.SetDeadline(dl)
		}
		stop := context.AfterFunc(ctx, func() { _ = c.Close() })
		defer stop()
		if err := sc.setup(); err != nil {
			return err
		}
		for _, o := range outputs {
			name := o.Name
			if ctx.Err() != nil {
				return ctx.Err()
			}
			id, ok := sc.outputs[name]
			if !ok && len(sc.outputs) == 1 && sc.unnamed {
				// An old wl_output (before v4) has no name; with one
				// output there is nothing to mix up.
				for _, v := range sc.outputs {
					id, ok = v, true
				}
			}
			if !ok {
				continue
			}
			if err := sc.capture(id, func(f *Frame) { use(name, f) }); err != nil {
				return err
			}
		}
		return nil
	}
}

type screencopy struct {
	w       *wlWire
	next    uint32
	shm     uint32
	manager uint32
	mgrVer  uint32
	outputs map[string]uint32 // name -> wl_output
	unnamed bool
}

func (sc *screencopy) newID() uint32 {
	id := sc.next
	sc.next++
	return id
}

// roundtrip sends wl_display.sync and handles events until its done,
// passing every other event to on.
func (sc *screencopy) roundtrip(on func(m wlMsg) error) error {
	cb := sc.newID()
	if err := sc.w.send(1, wlDisplaySync, newArgs().u(cb)); err != nil {
		return err
	}
	for {
		m, err := sc.w.read()
		if err != nil {
			return err
		}
		if m.obj == cb && m.op == wlCallbackDone {
			return nil
		}
		if err := sc.common(m); err != nil {
			return err
		}
		if err := on(m); err != nil {
			return err
		}
	}
}

// common handles wl_display's error.
func (sc *screencopy) common(m wlMsg) error {
	if m.obj == 1 && m.op == wlDisplayError {
		obj, code, msg := m.arg.u(), m.arg.u(), m.arg.s()
		return fmt.Errorf("wayland: error %d on object %d: %s", code, obj, msg)
	}
	return nil
}

type wlGlobal struct {
	name    uint32
	iface   string
	version uint32
}

func (sc *screencopy) bind(g wlGlobal, reg uint32, version uint32) (uint32, error) {
	id := sc.newID()
	return id, sc.w.send(reg, wlRegistryBind, newArgs().u(g.name).s(g.iface).u(version).u(id))
}

// setup binds wl_shm, the screencopy manager and every wl_output, and
// learns the outputs' names.
func (sc *screencopy) setup() error {
	reg := sc.newID()
	if err := sc.w.send(1, wlDisplayGetRegistry, newArgs().u(reg)); err != nil {
		return err
	}
	var globals []wlGlobal
	err := sc.roundtrip(func(m wlMsg) error {
		if m.obj == reg && m.op == wlRegistryGlobal {
			g := wlGlobal{name: m.arg.u(), iface: m.arg.s(), version: m.arg.u()}
			if m.arg.err != nil {
				return m.arg.err
			}
			globals = append(globals, g)
		}
		return nil
	})
	if err != nil {
		return err
	}
	outs := map[uint32]string{}
	for _, g := range globals {
		var err error
		switch g.iface {
		case "wl_shm":
			if sc.shm == 0 {
				sc.shm, err = sc.bind(g, reg, 1)
			}
		case "zwlr_screencopy_manager_v1":
			if sc.manager == 0 {
				sc.mgrVer = min(g.version, 3)
				sc.manager, err = sc.bind(g, reg, sc.mgrVer)
			}
		case "wl_output":
			var id uint32
			id, err = sc.bind(g, reg, min(g.version, 4))
			outs[id] = ""
			if g.version < 4 {
				sc.unnamed = true
			}
		}
		if err != nil {
			return err
		}
	}
	if sc.shm == 0 || sc.manager == 0 {
		return errors.New("wayland: the compositor offers no wlr-screencopy")
	}
	err = sc.roundtrip(func(m wlMsg) error {
		if _, ok := outs[m.obj]; ok && m.op == wlOutputName {
			outs[m.obj] = m.arg.s()
		}
		return nil
	})
	if err != nil {
		return err
	}
	sc.outputs = map[string]uint32{}
	for id, name := range outs {
		sc.outputs[name] = id
	}
	return nil
}

// capture copies one frame of output into a memfd-backed buffer and hands
// it to use while it is mapped. A frame the compositor refuses is skipped.
func (sc *screencopy) capture(output uint32, use func(*Frame)) error {
	frame := sc.newID()
	if err := sc.w.send(sc.manager, scManagerCaptureOutput, newArgs().u(frame).i(0).u(output)); err != nil {
		return err
	}
	var (
		format                uint32
		width, height, stride int
		haveShm               bool
		flags                 uint32
	)
	// The buffer's description: one wl_shm buffer event, and on v3 more
	// offers (dmabuf) until buffer_done.
	for {
		m, err := sc.w.read()
		if err != nil {
			return err
		}
		if err := sc.common(m); err != nil {
			return err
		}
		if m.obj != frame {
			continue
		}
		switch m.op {
		case scFrameBuffer:
			format = m.arg.u()
			width, height, stride = int(m.arg.u()), int(m.arg.u()), int(m.arg.u())
			haveShm = m.arg.err == nil
		case scFrameFailed:
			return nil
		}
		if (m.op == scFrameBufferDone) || (m.op == scFrameBuffer && sc.mgrVer < 3) {
			break
		}
	}
	if !haveShm || width <= 0 || height <= 0 || stride < 4*width {
		return nil
	}
	bgr := format == wlShmARGB8888 || format == wlShmXRGB8888
	if !bgr && format != wlShmABGR8888 && format != wlShmXBGR8888 {
		return nil // a format this crop does not read
	}
	size := stride * height
	fd, err := unix.MemfdCreate("sengu-switcher", unix.MFD_CLOEXEC)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		return err
	}
	pool, buffer := sc.newID(), sc.newID()
	if err := sc.w.send(sc.shm, wlShmCreatePool, newArgs().u(pool).withFD(fd).i(int32(size))); err != nil {
		return err
	}
	if err := sc.w.send(pool, wlShmPoolCreateBuffer, newArgs().u(buffer).i(0).i(int32(width)).i(int32(height)).i(int32(stride)).u(format)); err != nil {
		return err
	}
	if err := sc.w.send(frame, scFrameCopy, newArgs().u(buffer)); err != nil {
		return err
	}
	for {
		m, err := sc.w.read()
		if err != nil {
			return err
		}
		if err := sc.common(m); err != nil {
			return err
		}
		if m.obj != frame {
			continue
		}
		switch m.op {
		case scFrameFlags:
			flags = m.arg.u()
		case scFrameFailed:
			return nil
		case scFrameReady:
			mem, err := unix.Mmap(fd, 0, size, unix.PROT_READ, unix.MAP_SHARED)
			if err != nil {
				return err
			}
			use(&Frame{Width: width, Height: height, Stride: stride, Pix: mem, BGR: bgr, YInvert: flags&scFlagYInvert != 0})
			return unix.Munmap(mem)
		}
	}
}
