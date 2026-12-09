//! The JSON lines this helper speaks with the switcher (pkg/switcher/cosmic.go),
//! and the pixel work for a picture. No Wayland here, so it is unit-tested.

use base64::Engine;
use serde::{Deserialize, Serialize};

/// The app IDs never pictured: the switcher's own panel and the launcher.
pub const NO_PICTURE: [&str; 2] = ["sengu-switcher", "sengu-launcher"];

/// One line to the switcher.
#[derive(Debug, Serialize)]
#[serde(tag = "ev", rename_all = "lowercase")]
pub enum Out {
    /// A window's whole state, new or changed.
    Window {
        id: String,
        app_id: String,
        title: String,
        workspace: String,
        output: String,
        activated: bool,
        minimized: bool,
    },
    Closed {
        id: String,
    },
    /// The first list is complete.
    Ready,
    /// A picture: `w`×`h` RGBA pixels, `at` when the frame was finished
    /// (Unix time in nanoseconds).
    Picture {
        id: String,
        w: u32,
        h: u32,
        rgba: String,
        at: i64,
    },
    /// The capture request in front is done.
    Captured,
}

impl Out {
    pub fn line(&self) -> String {
        let mut s = serde_json::to_string(self).expect("plain data encodes");
        s.push('\n');
        s
    }

    pub fn picture(id: &str, w: u32, h: u32, rgba: &[u8], at: i64) -> Out {
        Out::Picture {
            id: id.to_string(),
            w,
            h,
            rgba: base64::engine::general_purpose::STANDARD.encode(rgba),
            at,
        }
    }
}

/// One request from the switcher.
#[derive(Debug, PartialEq, Deserialize)]
#[serde(tag = "req", rename_all = "lowercase")]
pub enum Req {
    Focus { id: String },
    Close { id: String },
    Capture { ids: Vec<String>, max_w: u32 },
}

impl Req {
    pub fn parse(line: &str) -> Result<Req, serde_json::Error> {
        serde_json::from_str(line)
    }
}

/// How a wl_shm buffer holds a pixel, in memory order.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Layout {
    /// ABGR8888 / XBGR8888: R, G, B, A (or X).
    Rgba { alpha: bool },
    /// ARGB8888 / XRGB8888: B, G, R, A (or X).
    Bgra { alpha: bool },
}

/// to_rgba copies `w`×`h` pixels, rows `stride` bytes apart, to tight RGBA
/// rows. A buffer without alpha gets an opaque one.
pub fn to_rgba(src: &[u8], w: usize, h: usize, stride: usize, layout: Layout) -> Vec<u8> {
    let mut out = vec![0u8; w * h * 4];
    for y in 0..h {
        let row = &src[y * stride..y * stride + w * 4];
        let dst = &mut out[y * w * 4..(y + 1) * w * 4];
        for (s, d) in row.chunks_exact(4).zip(dst.chunks_exact_mut(4)) {
            let (r, g, b, a, alpha) = match layout {
                Layout::Rgba { alpha } => (s[0], s[1], s[2], s[3], alpha),
                Layout::Bgra { alpha } => (s[2], s[1], s[0], s[3], alpha),
            };
            d.copy_from_slice(&[r, g, b, if alpha { a } else { 255 }]);
        }
    }
    out
}

/// scale shrinks tight RGBA pixels to at most `max_w` wide, keeping the
/// aspect, each pixel the average of the source pixels it covers. A picture
/// already narrow enough is returned as it is.
pub fn scale(src: Vec<u8>, w: u32, h: u32, max_w: u32) -> (Vec<u8>, u32, u32) {
    if max_w == 0 || w <= max_w {
        return (src, w, h);
    }
    let (sw, sh) = (w as u64, h as u64);
    let dw = max_w as u64;
    let dh = ((sh * dw + sw / 2) / sw).max(1);
    let mut out = vec![0u8; (dw * dh * 4) as usize];
    for dy in 0..dh {
        let (y0, y1) = (dy * sh / dh, ((dy + 1) * sh / dh).max(dy * sh / dh + 1));
        for dx in 0..dw {
            let (x0, x1) = (dx * sw / dw, ((dx + 1) * sw / dw).max(dx * sw / dw + 1));
            let mut sum = [0u64; 4];
            for y in y0..y1 {
                for x in x0..x1 {
                    let i = ((y * sw + x) * 4) as usize;
                    for c in 0..4 {
                        sum[c] += src[i + c] as u64;
                    }
                }
            }
            let n = (y1 - y0) * (x1 - x0);
            let o = ((dy * dw + dx) * 4) as usize;
            for c in 0..4 {
                out[o + c] = ((sum[c] + n / 2) / n) as u8;
            }
        }
    }
    (out, dw as u32, dh as u32)
}

/// The capture requests waiting for the one being served: only the newest
/// is kept. One that a newer request replaced is still answered, with no
/// pictures, in its place in the order, so every request gets its
/// "captured" in the order it came.
#[derive(Debug)]
pub struct CaptureQueue<T> {
    waiting: Option<T>,
    replaced: usize,
}

impl<T> Default for CaptureQueue<T> {
    fn default() -> Self {
        CaptureQueue {
            waiting: None,
            replaced: 0,
        }
    }
}

impl<T> CaptureQueue<T> {
    pub fn push(&mut self, req: T) {
        if self.waiting.replace(req).is_some() {
            self.replaced += 1;
        }
    }

    /// Takes the next request to serve, after the number of replaced
    /// requests to answer first (each with an empty "captured").
    pub fn take(&mut self) -> (usize, Option<T>) {
        (std::mem::take(&mut self.replaced), self.waiting.take())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn window_line() {
        let l = Out::Window {
            id: "tl-1".into(),
            app_id: "foot".into(),
            title: "say \"hi\"".into(),
            workspace: "1".into(),
            output: "eDP-1".into(),
            activated: true,
            minimized: false,
        }
        .line();
        assert_eq!(
            l,
            "{\"ev\":\"window\",\"id\":\"tl-1\",\"app_id\":\"foot\",\"title\":\"say \\\"hi\\\"\",\"workspace\":\"1\",\"output\":\"eDP-1\",\"activated\":true,\"minimized\":false}\n"
        );
    }

    #[test]
    fn other_lines() {
        assert_eq!(
            Out::Closed { id: "a".into() }.line(),
            "{\"ev\":\"closed\",\"id\":\"a\"}\n"
        );
        assert_eq!(Out::Ready.line(), "{\"ev\":\"ready\"}\n");
        assert_eq!(Out::Captured.line(), "{\"ev\":\"captured\"}\n");
        assert_eq!(
            Out::picture("a", 2, 1, &[255, 0, 0, 255, 0, 0, 255, 255], 7).line(),
            "{\"ev\":\"picture\",\"id\":\"a\",\"w\":2,\"h\":1,\"rgba\":\"/wAA/wAA//8=\",\"at\":7}\n"
        );
    }

    #[test]
    fn requests() {
        assert_eq!(
            Req::parse(r#"{"req":"focus","id":"a"}"#).unwrap(),
            Req::Focus { id: "a".into() }
        );
        assert_eq!(
            Req::parse(r#"{"req":"close","id":"b"}"#).unwrap(),
            Req::Close { id: "b".into() }
        );
        assert_eq!(
            Req::parse(r#"{"req":"capture","ids":["a","b"],"max_w":320}"#).unwrap(),
            Req::Capture {
                ids: vec!["a".into(), "b".into()],
                max_w: 320
            }
        );
        assert!(Req::parse(r#"{"req":"explode"}"#).is_err());
    }

    #[test]
    fn pixel_layouts() {
        // One row of two pixels, a padded stride of 12 bytes.
        let src = [1, 2, 3, 4, 5, 6, 7, 8, 0xee, 0xee, 0xee, 0xee];
        assert_eq!(
            to_rgba(&src, 2, 1, 12, Layout::Rgba { alpha: true }),
            [1, 2, 3, 4, 5, 6, 7, 8]
        );
        assert_eq!(
            to_rgba(&src, 2, 1, 12, Layout::Rgba { alpha: false }),
            [1, 2, 3, 255, 5, 6, 7, 255]
        );
        assert_eq!(
            to_rgba(&src, 2, 1, 12, Layout::Bgra { alpha: true }),
            [3, 2, 1, 4, 7, 6, 5, 8]
        );
        assert_eq!(
            to_rgba(&src, 2, 1, 12, Layout::Bgra { alpha: false }),
            [3, 2, 1, 255, 7, 6, 5, 255]
        );
    }

    #[test]
    fn capture_queue_keeps_the_newest() {
        let mut q = CaptureQueue::default();
        assert_eq!(q.take(), (0, None));
        q.push(1);
        assert_eq!(q.take(), (0, Some(1)));
        for i in 2..=5 {
            q.push(i);
        }
        // 2, 3 and 4 were replaced: three empty answers, then 5.
        assert_eq!(q.take(), (3, Some(5)));
        assert_eq!(q.take(), (0, None));
    }

    #[test]
    fn scaling() {
        // Narrow enough: unchanged.
        let (p, w, h) = scale(vec![9; 16], 2, 2, 4);
        assert_eq!((p, w, h), (vec![9; 16], 2, 2));
        // 4×2 to 2 wide: 2×1, each the mean of a 2×2 block.
        let mut src = Vec::new();
        for v in [0u8, 100, 200, 250, 0, 100, 200, 250] {
            src.extend_from_slice(&[v, v, v, 255]);
        }
        let (p, w, h) = scale(src, 4, 2, 2);
        assert_eq!((w, h), (2, 1));
        assert_eq!(p, [50, 50, 50, 255, 225, 225, 225, 255]);
        // A tall picture keeps at least one row.
        let (_, w, h) = scale(vec![0; 1000 * 4], 1000, 1, 10);
        assert_eq!((w, h), (10, 1));
    }
}
