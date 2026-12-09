//! sengu-switcher-cosmic: the Sengu window switcher's helper on COSMIC.
//!
//! The switcher (pkg/switcher/cosmic.go) runs it and talks to it in JSON
//! lines (see proto.rs and the Go side for the protocol). It lists the
//! toplevels (ext-foreign-toplevel-list-v1 with zcosmic_toplevel_info_v1, and
//! ext-workspace-v1 for their workspace's name), activates and closes them
//! (zcosmic_toplevel_manager_v1), and pictures them
//! (ext-image-copy-capture-v1 with ext-foreign-toplevel-image-capture-source,
//! as COSMIC's own workspaces view does), so a minimised window or one on
//! another workspace gets a picture too. Pictures go to the switcher only,
//! in memory: the shm buffer is a memfd, and nothing is written to disk.
//! It exits when stdin closes.

mod proto;

use std::{
    collections::HashMap,
    io::{self, BufRead, Write},
    sync::atomic::{AtomicBool, Ordering},
    time::{Duration, SystemTime, UNIX_EPOCH},
};

use cosmic_client_toolkit::{
    cosmic_protocols::{
        toplevel_info::v1::client::zcosmic_toplevel_handle_v1::State,
        toplevel_management::v1::client::zcosmic_toplevel_manager_v1,
    },
    screencopy::{
        CaptureFrame, CaptureOptions, CaptureSession, CaptureSource, FailureReason, Formats, Frame,
        ScreencopyFrameData, ScreencopyFrameDataExt, ScreencopyHandler, ScreencopySessionData,
        ScreencopySessionDataExt, ScreencopyState,
    },
    sctk::{
        self,
        output::{OutputHandler, OutputState},
        reexports::{
            calloop::{
                EventLoop, LoopHandle,
                channel::{self, Channel},
                timer::{TimeoutAction, Timer},
            },
            calloop_wayland_source::WaylandSource,
        },
        registry::{ProvidesRegistryState, RegistryState},
        seat::{Capability, SeatHandler, SeatState},
        shm::{Shm, ShmHandler, raw::RawPool},
    },
    toplevel_info::{ToplevelInfo, ToplevelInfoHandler, ToplevelInfoState},
    toplevel_management::{ToplevelManagerHandler, ToplevelManagerState},
    wayland_client::{
        Connection, QueueHandle, WEnum,
        globals::registry_queue_init,
        protocol::{wl_buffer, wl_output, wl_seat, wl_shm},
    },
    wayland_protocols::ext::foreign_toplevel_list::v1::client::ext_foreign_toplevel_handle_v1::ExtForeignToplevelHandleV1,
    workspace::{WorkspaceHandler, WorkspaceState},
};

use proto::{CaptureQueue, Layout, NO_PICTURE, Out, Req};

/// How long one capture request may take; windows not pictured by then get
/// none.
const CAPTURE_TIMEOUT: Duration = Duration::from_secs(3);

/// How long to wait for COSMIC's first batch of toplevel state before
/// saying "ready" anyway (no windows, or no zcosmic_toplevel_info_v1).
const READY_TIMEOUT: Duration = Duration::from_millis(500);

struct Capture {
    ids: Vec<String>,
    max_w: u32,
}

/// The capture request being served.
struct Job {
    max_w: u32,
    sessions: HashMap<String, CaptureSession>,
    shots: HashMap<String, Shot>,
    /// Tells this job's timeout from a later job's.
    serial: u64,
}

struct App {
    conn: Connection,
    qh: QueueHandle<App>,
    handle: LoopHandle<'static, App>,
    registry_state: RegistryState,
    output_state: OutputState,
    seat_state: SeatState,
    shm: Shm,
    workspaces: WorkspaceState,
    toplevels: ToplevelInfoState,
    manager: Option<ToplevelManagerState>,
    screencopy: ScreencopyState,
    /// The last window line sent per id, so an unchanged state is not sent
    /// again.
    sent: HashMap<String, String>,
    queue: CaptureQueue<Capture>,
    job: Option<Job>,
    next_serial: u64,
    ready: bool,
    out: io::Stdout,
    exit: bool,
}

struct SessionData {
    session_data: ScreencopySessionData,
    id: String,
    /// The job it belongs to: events of an ended job's sessions and frames
    /// are ignored, so they cannot end or fill a later job's capture of the
    /// same window.
    serial: u64,
    started: AtomicBool,
}

impl ScreencopySessionDataExt for SessionData {
    fn screencopy_session_data(&self) -> &ScreencopySessionData {
        &self.session_data
    }
}

/// A frame's user data. It holds no pool or buffer: it is dropped inside
/// wayland-client while the connection's state is locked, and a pool
/// dropped there would send its destroy request and deadlock.
struct FrameData {
    frame_data: ScreencopyFrameData,
    id: String,
    serial: u64,
}

/// The buffer one window is captured into.
struct Shot {
    pool: RawPool,
    buffer: wl_buffer::WlBuffer,
    size: (u32, u32),
    layout: Layout,
}

impl Drop for Shot {
    fn drop(&mut self) {
        self.buffer.destroy();
    }
}

impl ScreencopyFrameDataExt for FrameData {
    fn screencopy_frame_data(&self) -> &ScreencopyFrameData {
        &self.frame_data
    }
}

fn now_ns() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos() as i64)
        .unwrap_or(0)
}

/// The shm format to ask for, from those the session offers: RGBA order
/// first (no swap), then BGRA.
fn pick_format(formats: &[wl_shm::Format]) -> Option<(wl_shm::Format, Layout)> {
    use wl_shm::Format as F;
    [
        (F::Abgr8888, Layout::Rgba { alpha: true }),
        (F::Xbgr8888, Layout::Rgba { alpha: false }),
        (F::Argb8888, Layout::Bgra { alpha: true }),
        (F::Xrgb8888, Layout::Bgra { alpha: false }),
    ]
    .into_iter()
    .find(|(f, _)| formats.contains(f))
}

impl App {
    fn write(&mut self, l: Out) {
        let mut out = self.out.lock();
        if out
            .write_all(l.line().as_bytes())
            .and_then(|_| out.flush())
            .is_err()
        {
            // The switcher is gone.
            self.exit = true;
        }
    }

    /// Says the first list is complete, once.
    fn send_ready(&mut self) {
        if !self.ready {
            self.ready = true;
            self.write(Out::Ready);
        }
    }

    fn find(&self, id: &str) -> Option<&ToplevelInfo> {
        self.toplevels.toplevels().find(|t| t.identifier == id)
    }

    /// The workspace label the panel shows after "Workspace": the
    /// workspace's name (COSMIC names them by number), else its first
    /// coordinate counted from 1.
    fn workspace_label(&self, info: &ToplevelInfo) -> String {
        let mut labels: Vec<String> = info
            .workspace
            .iter()
            .filter_map(|h| self.workspaces.workspace_info(h))
            .map(|w| {
                if !w.name.is_empty() {
                    w.name.clone()
                } else if let Some(c) = w.coordinates.first() {
                    (c + 1).to_string()
                } else {
                    String::new()
                }
            })
            .collect();
        labels.sort();
        labels.into_iter().next().unwrap_or_default()
    }

    fn output_name(&self, info: &ToplevelInfo) -> String {
        let mut names: Vec<String> = info
            .output
            .iter()
            .filter_map(|o| self.output_state.info(o).and_then(|i| i.name))
            .collect();
        names.sort();
        names.into_iter().next().unwrap_or_default()
    }

    fn window_line(&self, info: &ToplevelInfo) -> Out {
        Out::Window {
            id: info.identifier.clone(),
            app_id: info.app_id.clone(),
            title: info.title.clone(),
            workspace: self.workspace_label(info),
            output: self.output_name(info),
            activated: info.state.contains(&State::Activated),
            minimized: info.state.contains(&State::Minimized),
        }
    }

    /// Sends the window's state if it changed since the last line.
    fn send_window(&mut self, handle: &ExtForeignToplevelHandleV1) {
        let Some(info) = self.toplevels.info(handle) else {
            return;
        };
        if info.identifier.is_empty() {
            return;
        }
        let l = self.window_line(info);
        let id = info.identifier.clone();
        let text = l.line();
        if self.sent.get(&id) == Some(&text) {
            return;
        }
        self.sent.insert(id, text);
        self.write(l);
    }

    /// Sends every window whose state changed (a workspace renamed, an
    /// output's name known).
    fn send_all(&mut self) {
        let handles: Vec<_> = self
            .toplevels
            .toplevels()
            .map(|t| t.foreign_toplevel.clone())
            .collect();
        for h in handles {
            self.send_window(&h);
        }
    }

    fn request(&mut self, line: &str) {
        let req = match Req::parse(line) {
            Ok(r) => r,
            Err(e) => {
                eprintln!("sengu-switcher-cosmic: bad request: {e}");
                return;
            }
        };
        match req {
            Req::Focus { id } => self.focus(&id),
            Req::Close { id } => {
                if let (Some(m), Some(h)) = (
                    &self.manager,
                    self.find(&id).and_then(|t| t.cosmic_toplevel.clone()),
                ) {
                    m.manager.close(&h);
                }
            }
            Req::Capture { ids, max_w } => {
                self.queue.push(Capture { ids, max_w });
                self.next_capture();
            }
        }
        let _ = self.conn.flush();
    }

    /// Restores a minimised window, then activates it.
    fn focus(&mut self, id: &str) {
        let Some(m) = &self.manager else {
            eprintln!("sengu-switcher-cosmic: no zcosmic_toplevel_manager_v1");
            return;
        };
        let Some(info) = self.find(id) else {
            return;
        };
        let Some(h) = info.cosmic_toplevel.clone() else {
            return;
        };
        if info.state.contains(&State::Minimized) {
            m.manager.unset_minimized(&h);
        }
        match self.seat_state.seats().next() {
            Some(seat) => m.manager.activate(&h, &seat),
            None => eprintln!("sengu-switcher-cosmic: no seat to activate with"),
        }
    }

    /// Starts the next queued capture when none runs.
    fn next_capture(&mut self) {
        while self.job.is_none() {
            let (replaced, c) = self.queue.take();
            for _ in 0..replaced {
                self.write(Out::Captured);
            }
            let Some(c) = c else {
                return;
            };
            self.next_serial += 1;
            let serial = self.next_serial;
            let mut sessions = HashMap::new();
            for id in c.ids {
                if sessions.contains_key(&id) {
                    continue;
                }
                let Some(info) = self.find(&id) else {
                    continue;
                };
                if NO_PICTURE.contains(&info.app_id.as_str()) {
                    continue;
                }
                let source = CaptureSource::Toplevel(info.foreign_toplevel.clone());
                match self.screencopy.capturer().create_session(
                    &source,
                    CaptureOptions::empty(),
                    &self.qh,
                    SessionData {
                        session_data: ScreencopySessionData::default(),
                        id: id.clone(),
                        serial,
                        started: AtomicBool::new(false),
                    },
                ) {
                    Ok(s) => {
                        sessions.insert(id, s);
                    }
                    Err(e) => eprintln!("sengu-switcher-cosmic: {e}"),
                }
            }
            if sessions.is_empty() {
                self.write(Out::Captured);
                continue;
            }
            // The timer is not removed when the job ends early: it fires
            // and finds a later serial, or no job, and does nothing.
            let _ = self.handle.insert_source(
                Timer::from_duration(CAPTURE_TIMEOUT),
                move |_, _, app| {
                    if app.job.as_ref().is_some_and(|j| j.serial == serial) {
                        app.finish_job();
                    }
                    TimeoutAction::Drop
                },
            );
            self.job = Some(Job {
                max_w: c.max_w,
                sessions,
                shots: HashMap::new(),
                serial,
            });
        }
    }

    /// One window of the running capture is done, with or without a
    /// picture.
    /// Events of another job (one that ended) are ignored.
    fn finish_one(&mut self, serial: u64, id: &str) {
        let Some(job) = self.job.as_mut().filter(|j| j.serial == serial) else {
            return;
        };
        job.shots.remove(id);
        if job.sessions.remove(id).is_some() && job.sessions.is_empty() {
            self.finish_job();
        }
    }

    fn finish_job(&mut self) {
        if let Some(job) = self.job.take() {
            // Dropping the sessions destroys them.
            drop(job.sessions);
            self.write(Out::Captured);
        }
        self.next_capture();
    }
}

impl ProvidesRegistryState for App {
    fn registry(&mut self) -> &mut RegistryState {
        &mut self.registry_state
    }

    sctk::registry_handlers!(OutputState, SeatState);
}

impl OutputHandler for App {
    fn output_state(&mut self) -> &mut OutputState {
        &mut self.output_state
    }

    fn new_output(&mut self, _: &Connection, _: &QueueHandle<Self>, _: wl_output::WlOutput) {
        self.send_all();
    }

    fn update_output(&mut self, _: &Connection, _: &QueueHandle<Self>, _: wl_output::WlOutput) {
        self.send_all();
    }

    fn output_destroyed(&mut self, _: &Connection, _: &QueueHandle<Self>, _: wl_output::WlOutput) {}
}

impl SeatHandler for App {
    fn seat_state(&mut self) -> &mut SeatState {
        &mut self.seat_state
    }

    fn new_seat(&mut self, _: &Connection, _: &QueueHandle<Self>, _: wl_seat::WlSeat) {}

    fn new_capability(
        &mut self,
        _: &Connection,
        _: &QueueHandle<Self>,
        _: wl_seat::WlSeat,
        _: Capability,
    ) {
    }

    fn remove_capability(
        &mut self,
        _: &Connection,
        _: &QueueHandle<Self>,
        _: wl_seat::WlSeat,
        _: Capability,
    ) {
    }

    fn remove_seat(&mut self, _: &Connection, _: &QueueHandle<Self>, _: wl_seat::WlSeat) {}
}

impl ShmHandler for App {
    fn shm_state(&mut self) -> &mut Shm {
        &mut self.shm
    }
}

impl WorkspaceHandler for App {
    fn workspace_state(&mut self) -> &mut WorkspaceState {
        &mut self.workspaces
    }

    fn done(&mut self) {
        self.send_all();
    }
}

impl ToplevelInfoHandler for App {
    fn toplevel_info_state(&mut self) -> &mut ToplevelInfoState {
        &mut self.toplevels
    }

    /// COSMIC's batch of toplevel state is complete: the first one is the
    /// starting list (it can come later than the setup's roundtrips).
    fn info_done(&mut self, _: &Connection, _: &QueueHandle<Self>) {
        self.send_ready();
    }

    fn new_toplevel(
        &mut self,
        _: &Connection,
        _: &QueueHandle<Self>,
        toplevel: &ExtForeignToplevelHandleV1,
    ) {
        self.send_window(toplevel);
    }

    fn update_toplevel(
        &mut self,
        _: &Connection,
        _: &QueueHandle<Self>,
        toplevel: &ExtForeignToplevelHandleV1,
    ) {
        self.send_window(toplevel);
    }

    fn toplevel_closed(
        &mut self,
        _: &Connection,
        _: &QueueHandle<Self>,
        toplevel: &ExtForeignToplevelHandleV1,
    ) {
        let Some(id) = self.toplevels.info(toplevel).map(|t| t.identifier.clone()) else {
            return;
        };
        if self.sent.remove(&id).is_some() {
            self.write(Out::Closed { id: id.clone() });
        }
        // The running job's capture of it ends.
        if let Some(serial) = self.job.as_ref().map(|j| j.serial) {
            self.finish_one(serial, &id);
        }
    }
}

impl ToplevelManagerHandler for App {
    fn toplevel_manager_state(&mut self) -> &mut ToplevelManagerState {
        self.manager.as_mut().expect("bound")
    }

    fn capabilities(
        &mut self,
        _: &Connection,
        _: &QueueHandle<Self>,
        _: Vec<WEnum<zcosmic_toplevel_manager_v1::ZcosmicToplelevelManagementCapabilitiesV1>>,
    ) {
    }
}

impl ScreencopyHandler for App {
    fn screencopy_state(&mut self) -> &mut ScreencopyState {
        &mut self.screencopy
    }

    fn init_done(
        &mut self,
        _: &Connection,
        qh: &QueueHandle<Self>,
        session: &CaptureSession,
        formats: &Formats,
    ) {
        let Some(data) = session.data::<SessionData>() else {
            return;
        };
        // The formats are sent again when they change: one frame only.
        if data.started.swap(true, Ordering::SeqCst) {
            return;
        }
        let (id, serial) = (data.id.clone(), data.serial);
        let (w, h) = formats.buffer_size;
        let Some((format, layout)) = pick_format(&formats.shm_formats) else {
            eprintln!("sengu-switcher-cosmic: {id}: no shm format to capture in");
            self.finish_one(serial, &id);
            return;
        };
        if w == 0 || h == 0 || w > 16384 || h > 16384 {
            self.finish_one(serial, &id);
            return;
        }
        let Some(job) = self
            .job
            .as_mut()
            .filter(|j| j.serial == serial && j.sessions.contains_key(&id))
        else {
            return;
        };
        let mut pool = match RawPool::new(w as usize * h as usize * 4, &self.shm) {
            Ok(p) => p,
            Err(e) => {
                eprintln!("sengu-switcher-cosmic: {id}: {e}");
                self.finish_one(serial, &id);
                return;
            }
        };
        let buffer = pool.create_buffer(0, w as i32, h as i32, w as i32 * 4, format, (), qh);
        session.capture(
            &buffer,
            &[],
            qh,
            FrameData {
                frame_data: ScreencopyFrameData::default(),
                id: id.clone(),
                serial,
            },
        );
        job.shots.insert(
            id,
            Shot {
                pool,
                buffer,
                size: (w, h),
                layout,
            },
        );
    }

    fn stopped(&mut self, _: &Connection, _: &QueueHandle<Self>, session: &CaptureSession) {
        if let Some((serial, id)) = session
            .data::<SessionData>()
            .map(|d| (d.serial, d.id.clone()))
        {
            self.finish_one(serial, &id);
        }
    }

    fn ready(&mut self, _: &Connection, _: &QueueHandle<Self>, frame: &CaptureFrame, _: Frame) {
        let at = now_ns();
        let Some((serial, id)) = frame.data::<FrameData>().map(|d| (d.serial, d.id.clone())) else {
            return;
        };
        // A late frame of an ended job: its buffer is gone, and the
        // running job's buffer for this window is not its to read.
        let Some(job) = self.job.as_mut().filter(|j| j.serial == serial) else {
            return;
        };
        let max_w = job.max_w;
        if let Some(mut shot) = job.shots.remove(&id) {
            let (w, h) = shot.size;
            let rgba = proto::to_rgba(
                shot.pool.mmap(),
                w as usize,
                h as usize,
                w as usize * 4,
                shot.layout,
            );
            drop(shot);
            let (pix, pw, ph) = proto::scale(rgba, w, h, max_w);
            self.write(Out::picture(&id, pw, ph, &pix, at));
        }
        self.finish_one(serial, &id);
    }

    fn failed(
        &mut self,
        _: &Connection,
        _: &QueueHandle<Self>,
        frame: &CaptureFrame,
        reason: WEnum<FailureReason>,
    ) {
        let Some((serial, id)) = frame.data::<FrameData>().map(|d| (d.serial, d.id.clone())) else {
            return;
        };
        eprintln!("sengu-switcher-cosmic: {id}: capture failed: {reason:?}");
        self.finish_one(serial, &id);
    }
}

sctk::delegate_output!(App);
sctk::delegate_registry!(App);
sctk::delegate_seat!(App);
sctk::delegate_shm!(App);
cosmic_client_toolkit::delegate_toplevel_info!(App);
cosmic_client_toolkit::delegate_toplevel_manager!(App);
cosmic_client_toolkit::delegate_workspace!(App);
cosmic_client_toolkit::delegate_screencopy!(App);
cosmic_client_toolkit::wayland_client::delegate_noop!(App: ignore wl_buffer::WlBuffer);

/// Reads stdin lines on a thread; the channel closes at end of input.
fn stdin_lines() -> Channel<String> {
    let (tx, rx) = channel::channel();
    std::thread::spawn(move || {
        for line in io::stdin().lock().lines() {
            let Ok(line) = line else { break };
            if tx.send(line).is_err() {
                break;
            }
        }
    });
    rx
}

fn run() -> Result<(), Box<dyn std::error::Error>> {
    let conn = Connection::connect_to_env()?;
    let (globals, mut queue) = registry_queue_init::<App>(&conn)?;
    let qh = queue.handle();
    let mut event_loop: EventLoop<'static, App> = EventLoop::try_new()?;
    let registry_state = RegistryState::new(&globals);
    // Workspaces before toplevels, so a toplevel's workspace is known when
    // the toplevel names it.
    let workspaces = WorkspaceState::new(&registry_state, &qh);
    let toplevels = ToplevelInfoState::try_new(&registry_state, &qh)
        .ok_or("the compositor has no ext-foreign-toplevel-list-v1")?;
    let manager = ToplevelManagerState::try_new(&registry_state, &qh);
    let mut app = App {
        conn: conn.clone(),
        qh: qh.clone(),
        handle: event_loop.handle(),
        output_state: OutputState::new(&globals, &qh),
        seat_state: SeatState::new(&globals, &qh),
        shm: Shm::bind(&globals, &qh)?,
        screencopy: ScreencopyState::new(&globals, &qh),
        registry_state,
        workspaces,
        toplevels,
        manager,
        sent: HashMap::new(),
        queue: CaptureQueue::default(),
        job: None,
        next_serial: 0,
        ready: false,
        out: io::stdout(),
        exit: false,
    };
    // The globals, then the toplevels and workspaces, then their COSMIC
    // state. cosmic-comp may send the state with its next batch (its
    // info "done"), after these roundtrips: "ready" waits for that batch,
    // or READY_TIMEOUT.
    for _ in 0..3 {
        queue.roundtrip(&mut app)?;
    }
    event_loop
        .handle()
        .insert_source(Timer::from_duration(READY_TIMEOUT), |_, _, app| {
            app.send_ready();
            TimeoutAction::Drop
        })
        .map_err(|e| e.error)?;

    WaylandSource::new(conn, queue).insert(event_loop.handle())?;
    event_loop
        .handle()
        .insert_source(stdin_lines(), |ev, _, app: &mut App| match ev {
            channel::Event::Msg(line) => app.request(&line),
            channel::Event::Closed => app.exit = true,
        })
        .map_err(|e| e.error)?;
    while !app.exit {
        event_loop.dispatch(None, &mut app)?;
    }
    Ok(())
}

fn main() {
    if let Err(e) = run() {
        eprintln!("sengu-switcher-cosmic: {e}");
        std::process::exit(1);
    }
}
