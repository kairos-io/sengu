//! The Sengu mark at the left of the COSMIC top bar. Clicking it opens the
//! Sengu menu (`sengu-menu`), which Super+Escape also opens.
//!
//! The button has a fixed size on purpose: the workspaces come right after it
//! in the bar, so anything here that changes width moves them under the
//! pointer.
//!
//! See docs/superpowers/specs/2026-11-20-sengu-look-design.md, "Top bar: the
//! Sengu mark".

use std::{process::Command, sync::LazyLock};

use cosmic::{
    Element, Task, app, iced,
    widget::{self, Id, autosize},
};

/// The mark: the small drawing of docs/assets/sengu-mark.svg (two slots under
/// a line, one filled; the shapes cmd/sengu/icons.go draws for the tray)
/// without its colours, drawn as a symbolic icon so it takes the panel's text
/// colour. The same file is installed as the applet's icon.
const MARK_SVG: &[u8] = include_bytes!("../data/icons/scalable/apps/io.kairos.Sengu.Mark-symbolic.svg");

/// The program the mark opens.
const MENU: &str = "sengu-menu";

static AUTOSIZE_MAIN_ID: LazyLock<Id> = LazyLock::new(|| Id::new("autosize-main"));

fn main() -> iced::Result {
    tracing_subscriber::fmt::init();
    let _ = tracing_log::LogTracer::init();
    cosmic::applet::run::<Mark>(())
}

struct Mark {
    core: cosmic::app::Core,
}

#[derive(Debug, Clone)]
enum Message {
    Press,
}

impl cosmic::Application for Mark {
    type Message = Message;
    type Executor = cosmic::SingleThreadExecutor;
    type Flags = ();
    const APP_ID: &'static str = "io.kairos.Sengu.Mark";

    fn init(core: cosmic::app::Core, _flags: ()) -> (Self, app::Task<Message>) {
        (Self { core }, Task::none())
    }

    fn core(&self) -> &cosmic::app::Core {
        &self.core
    }

    fn core_mut(&mut self) -> &mut cosmic::app::Core {
        &mut self.core
    }

    fn style(&self) -> Option<iced::theme::Style> {
        Some(cosmic::applet::style())
    }

    fn update(&mut self, message: Message) -> app::Task<Message> {
        match message {
            Message::Press => {
                // The panel's Wayland socket is this applet's, not the menu's.
                match Command::new(MENU).env_remove("WAYLAND_SOCKET").spawn() {
                    Ok(mut child) => {
                        std::thread::spawn(move || {
                            let _ = child.wait();
                        });
                    }
                    Err(err) => tracing::error!("cannot start {MENU}: {err}"),
                }
            }
        }
        Task::none()
    }

    fn view(&self) -> Element<'_, Message> {
        let mark = widget::icon::from_svg_bytes(MARK_SVG).symbolic(true);
        autosize::autosize(
            self.core
                .applet
                .icon_button_from_handle(mark)
                .on_press_down(Message::Press),
            AUTOSIZE_MAIN_ID.clone(),
        )
        .into()
    }
}

#[cfg(test)]
mod tests {
    /// The `d` attribute of every path of an SVG, in order.
    fn paths(svg: &str) -> Vec<&str> {
        let mut out = Vec::new();
        let mut rest = svg;
        while let Some(i) = rest.find(" d=\"") {
            let v = &rest[i + 4..];
            let end = v.find('"').unwrap();
            out.push(&v[..end]);
            rest = &v[end..];
        }
        out
    }

    #[test]
    fn mark_is_the_sengu_mark_without_colours() {
        // The line, the filled slot, and the open slot: an outer square and,
        // wound the other way, the hole in it.
        let mark = std::str::from_utf8(super::MARK_SVG).unwrap();
        assert_eq!(
            paths(mark),
            ["M8 26H92V32H8Z", "M8 40H46V78H8Z", "M54 40H92V78H54ZM60 46V72H86V46Z"]
        );
        assert!(!mark.contains("fill"), "a symbolic icon takes the panel's colour");
        assert!(!mark.contains("stroke"), "filled shapes only, as stock symbolic icons");
    }

    /// The numbers after `attr="` in an SVG, e.g. a path's coordinates.
    fn numbers(svg: &str, attr: &str) -> Vec<f32> {
        let start = svg.find(&format!(" {attr}=\"")).unwrap() + attr.len() + 3;
        let value = &svg[start..start + svg[start..].find('"').unwrap()];
        value
            .split(|c: char| !(c.is_ascii_digit() || c == '.'))
            .filter(|n| !n.is_empty())
            .map(|n| n.parse().unwrap())
            .collect()
    }

    #[test]
    fn mark_fills_its_icon_like_a_stock_symbolic_icon() {
        // The stock 16 px symbolic icons reach to about a pixel of their
        // edges. The mark is wider than it is tall: its paths span 8-92 x
        // 26-78 of the 100 box, and the icon's square viewBox is cropped to
        // their width so the mark in the bar is as wide as its neighbours.
        let mark = std::str::from_utf8(super::MARK_SVG).unwrap();
        let view = numbers(mark, "viewBox");
        assert_eq!(view.len(), 4);
        assert_eq!(view[2], view[3], "square");
        // What the three paths span (mark_is_the_sengu_mark_without_colours
        // holds them to these numbers).
        let (lo_x, hi_x, lo_y, hi_y) = (8.0_f32, 92.0_f32, 26.0_f32, 78.0_f32);
        assert!(lo_x >= view[0] && lo_y >= view[1], "the mark is inside the viewBox");
        assert!(hi_x <= view[0] + view[2] && hi_y <= view[1] + view[3]);
        let px = 16.0 / view[3];
        assert!((hi_x - lo_x) * px >= 15.0, "{} px wide at 16 px", (hi_x - lo_x) * px);
        // Centred: the margins differ by under half a pixel.
        let (top, bottom) = (lo_y - view[1], view[1] + view[3] - hi_y);
        let (left, right) = (lo_x - view[0], view[0] + view[2] - hi_x);
        assert!((top - bottom).abs() * px < 0.5 && (left - right).abs() * px < 0.5);
    }
}
