#!/usr/bin/env python3
"""Tests for tools/gen-shortcuts.py. Run: python3 tools/test_gen_shortcuts.py"""

import importlib.util
import os
import shutil
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("gen_shortcuts", os.path.join(HERE, "gen-shortcuts.py"))
gen = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gen)


def write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        f.write(text)


def rows(text):
    return [tuple(l.split("\t")) for l in text.splitlines() if not l.startswith("#")]


def i3_sheet(text):
    with tempfile.TemporaryDirectory() as d:
        p = os.path.join(d, "config")
        write(p, text)
        return rows(gen.sheet(gen.parse_i3([p])))


class I3Parse(unittest.TestCase):
    def test_variables_flags_and_merge(self):
        got = i3_sheet("""\
set $mod Mod4
set $left h
set $right l
# help-section: Windows
# help+: Move focus
bindsym $mod+$left focus left
bindsym $mod+$right focus right
bindsym $mod+Left focus left
# help: Lock
bindsym --locked $mod+Mod1+l exec lock
""")
        self.assertEqual(got, [
            ("Windows", "Super + H / L / Left", "Move focus"),
            ("Windows", "Super + Alt + L", "Lock"),
        ])

    def test_undocumented_bindings_are_left_out(self):
        self.assertEqual(i3_sheet("set $mod Mod4\nbindsym $mod+x kill\n"), [])

    def test_single_help_covers_one_binding(self):
        got = i3_sheet("set $mod Mod4\n# help: One\nbindsym $mod+a x\nbindsym $mod+b y\n")
        self.assertEqual(got, [("Basics", "Super + A", "One")])

    def test_blank_line_and_comment_end_a_run(self):
        got = i3_sheet("""\
set $mod Mod4
# help+: Run
bindsym $mod+a x

bindsym $mod+b y
# help+: Run2
bindsym $mod+c z
# another comment
bindsym $mod+d w
""")
        self.assertEqual(got, [("Basics", "Super + A", "Run"), ("Basics", "Super + C", "Run2")])

    def test_binding_in_a_mode_block_needs_its_own_help(self):
        got = i3_sheet("""\
set $mod Mod4
# help: Resize
bindsym $mod+r mode "resize"
mode "resize" {
    bindsym Return mode "default"
}
""")
        self.assertEqual(got, [("Basics", "Super + R", "Resize")])

    def test_digit_range_and_variable_prefix(self):
        text = "set $mod Mod4\nset $ws1 \"1\"\nset $ws10 \"10\"\n# help+: Go\n"
        text += "".join("bindsym $mod+%s workspace number $ws\n" % k for k in "1234567890")
        self.assertEqual(i3_sheet(text), [("Basics", "Super + 1 ... 0", "Go")])

    def test_literal_row(self):
        got = i3_sheet("# help-row: Windows | Super + drag | Move a window\n")
        self.assertEqual(got, [("Windows", "Super + drag", "Move a window")])

    def test_bad_help_row(self):
        with self.assertRaises(gen.Error):
            i3_sheet("# help-row: Windows | only two\n")

    def test_unknown_modifier(self):
        with self.assertRaises(gen.Error):
            i3_sheet("# help: X\nbindsym Hyper+a x\n")

    def test_bindcode_names_the_key_above_tab(self):
        got = i3_sheet("# help+: Switch\nbindsym Mod1+Tab x\nbindcode Mod1+49 y\n")
        self.assertEqual(got, [("Basics", "Alt + Tab / `", "Switch")])

    def test_bindcode_with_flags(self):
        got = i3_sheet("# help: Y\nbindcode --release Mod1+49 y\n")
        self.assertEqual(got, [("Basics", "Alt + `", "Y")])

    def test_unknown_bindcode(self):
        with self.assertRaises(gen.Error):
            i3_sheet("# help: X\nbindcode Mod1+50 x\n")


class NiriParse(unittest.TestCase):
    def test_binds_block_only(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "config.kdl")
            write(p, """\
// help: Outside
Mod+Z { nope; }
binds {
    // help-section: System
    // help: Overview
    Mod+Shift+Slash { show-hotkey-overlay; }
    // help+: Close
    Mod+Q repeat=false { close-window; }
    Mod+Shift+Q { close-window; }
}
// help: After
Mod+Y { nope; }
""")
            got = rows(gen.sheet(gen.parse_niri(p)))
        self.assertEqual(got, [
            ("System", "Super + Shift + /", "Overview"),
            ("System", "Super + Q / Super + Shift + Q", "Close"),
        ])

    def test_section_order(self):
        text = gen.sheet([("System", "a", "x"), ("Zeta", "b", "y"), ("Basics", "c", "z")])
        self.assertEqual([r[0] for r in rows(text)], ["Basics", "System", "Zeta"])


class Cosmic(unittest.TestCase):
    def test_needle_must_be_in_the_dockerfile(self):
        with tempfile.TemporaryDirectory() as d:
            src, dock = os.path.join(d, "c.txt"), os.path.join(d, "Dockerfile")
            write(src, "Basics | Super + A | Apps @ needle\n")
            write(dock, "RUN nothing\n")
            with self.assertRaises(gen.Error):
                gen.parse_cosmic(src, dock)
            write(dock, "RUN needle\n")
            self.assertEqual(gen.parse_cosmic(src, dock), [("Basics", "Super + A", "Apps")])


def bindings_of(text, niri=False):
    with tempfile.TemporaryDirectory() as d:
        p = os.path.join(d, "config")
        write(p, text)
        found = set()
        if niri:
            gen.parse_niri(p, found)
        else:
            gen.parse_i3([p], found)
        return found


class Bindings(unittest.TestCase):
    def test_bindings_sway(self):
        got = bindings_of("""\
set $mod Mod4
bindsym $mod+Shift+q kill
# help: Terminal
bindsym $mod+Return exec foot
bindcode Mod1+49 exec switch
bindsym --release --to-code $mod+Ctrl+Mod1+BackSpace exec x
bindsym --locked XF86AudioMute exec mute
mode "resize" {
    bindsym Left resize shrink width 10px
    bindsym Return mode "default"
}
bar {
    bindsym button4 nop
}
bindsym $mod+r mode "resize"
""")
        self.assertEqual(got, {
            "Super+Shift+q", "Super+Return", "Alt+grave", "Super+Ctrl+Alt+BackSpace",
            "XF86AudioMute", "Super+r"})

    def test_bindings_niri(self):
        got = bindings_of("""\
binds {
    Mod+Shift+Slash { show-hotkey-overlay; }
    Alt+Tab { spawn "x"; }
    XF86AudioMute allow-when-locked=true { spawn "y"; }
    Mod+Ctrl+C {
        spawn "z";
    }
}
""", niri=True)
        self.assertEqual(got, {"Super+Shift+slash", "Alt+Tab", "XF86AudioMute", "Super+Ctrl+c"})

    def test_bindings_page_keys_are_prior_and_next(self):
        got = bindings_of("""\
binds {
    Mod+Page_Down { focus-workspace-down; }
    Mod+Shift+page_up { move-column-to-workspace-up; }
    Mod+Ctrl+Prior { x; }
}
""", niri=True)
        self.assertEqual(got, {"Super+Next", "Super+Shift+Prior", "Super+Ctrl+Prior"})
        self.assertEqual(gen.canonical(["Mod4"], "Page_Up"), "Super+Prior")

    def test_bindings_check_stale(self):
        with tempfile.TemporaryDirectory() as d:
            for rel in ("rootfs/sway/etc/sway/config", "rootfs/i3/etc/i3/config",
                        "rootfs/niri/etc/niri/config.kdl", "tools/shortcuts-cosmic.txt",
                        "Dockerfile"):
                dst = os.path.join(d, rel)
                os.makedirs(os.path.dirname(dst), exist_ok=True)
                shutil.copy(os.path.join(gen.ROOT, rel), dst)
            self.assertEqual(gen.main(["--root", d]), 0)
            self.assertEqual(gen.main(["--check", "--root", d]), 0)
            path = os.path.join(d, "rootfs/sway", gen.BINDINGS_OUT)
            with open(path, "a", encoding="utf-8") as f:
                f.write("Super+z\n")
            self.assertEqual(gen.main(["--check", "--root", d]), 1)
            self.assertEqual(gen.main(["--root", d]), 0)
            self.assertEqual(gen.main(["--check", "--root", d]), 0)


class Repository(unittest.TestCase):
    """The committed sheets, the real configs and the real sengu-help."""

    def test_committed_sheets_are_current(self):
        self.assertEqual(gen.main(["--check"]), 0)

    def test_tiling_variants_document_the_help_key(self):
        # AGENTS.md: Super+F1 opens the shortcut sheet on the tiling variants.
        for v in ("sway", "i3", "niri"):
            with open(os.path.join(gen.ROOT, "rootfs", v, gen.OUT), encoding="utf-8") as f:
                got = rows(f.read())
            self.assertIn(("Basics", "Super + F1", "This help"), got, v)

    def test_every_variant_documents_the_sengu_menu(self):
        for v in ("sway", "i3", "niri", "cosmic"):
            with open(os.path.join(gen.ROOT, "rootfs", v, gen.OUT), encoding="utf-8") as f:
                keys = [r[1] for r in rows(f.read())]
            self.assertIn("Super + Escape", keys, v)

    def test_every_variant_documents_the_switcher(self):
        # AGENTS.md: the window switcher on Alt+Tab, Alt+` for one app.
        for v in ("sway", "i3", "niri", "cosmic"):
            with open(os.path.join(gen.ROOT, "rootfs", v, gen.OUT), encoding="utf-8") as f:
                got = rows(f.read())
            self.assertIn(("Windows", "Alt + Tab / Alt + Shift + Tab", "Switch apps (Shift goes back)"), got, v)
            self.assertIn(("Windows", "Alt + `", "Switch between the windows of one app"), got, v)


if __name__ == "__main__":
    unittest.main()
