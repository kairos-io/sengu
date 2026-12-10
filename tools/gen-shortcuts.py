#!/usr/bin/env python3
"""Generate the keyboard shortcut sheet of each variant from its real config.

    gen-shortcuts.py [--check] [--root DIR]

sengu-help (Super+F1) shows rootfs/<variant>/usr/share/sengu/shortcuts.txt.
Sway, i3 and niri also get usr/share/sengu/bindings.txt: every bound key
combination (documented or not, default mode only) in the canonical form
Super+Ctrl+Alt+Shift+keysym, which the Keyboard shortcuts page refuses to reuse.
This script writes that file from the key bindings of the variant, so the
sheet cannot drift from the config. With --check it writes nothing and exits 1
when a committed sheet differs from what the configs give (CI runs this).

Sources
  sway  rootfs/sway/etc/sway/config, then etc/sway/config.d/* (bindsym, and
        bindcode for the keycodes in KEYCODES)
  i3    rootfs/i3/etc/i3/config, then etc/i3/config.d/*
  niri  rootfs/niri/etc/niri/config.kdl (the binds block)
  cosmic  tools/shortcuts-cosmic.txt: COSMIC keeps its defaults upstream, so
        the keys Sengu documents are listed by hand. A line may end with
        "@ TEXT": the script fails unless the Dockerfile contains TEXT, which
        ties the line to the override Sengu applies.

Descriptions come from comments in the config. A comment must be on its own
line, directly above the binding, because i3 and sway read "#" after a command
as part of the command:

    # help-section: Basics        the section of the rows that follow
    # help: Open a terminal       describes the next binding
    # help+: Move focus           describes the next binding and every
                                  binding on the lines right after it
    # help-row: System | Super + drag | Move a floating window
                                  a row that is not a key binding

("//" starts these comments in niri's KDL.) The description ends at a blank
line, at any other comment or at a line that is not a binding. A binding with
no description is left out of the sheet. Rows with the same section and
description are merged: Super + Left and Super + H become "Super + Left / H".

Output, one row per line, tab separated: SECTION, KEYS, DESCRIPTION. Lines
that start with "#" are comments.
"""

import argparse
import glob
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT = "usr/share/sengu/shortcuts.txt"
BINDINGS_OUT = "usr/share/sengu/bindings.txt"

# Sheet order of the sections; any other section follows, alphabetically.
SECTIONS = ["Basics", "Windows", "Workspaces", "System"]

MODS = {
    "mod4": "Super", "super": "Super", "mod": "Super",
    "mod1": "Alt", "alt": "Alt",
    "shift": "Shift",
    "ctrl": "Ctrl", "control": "Ctrl",
}
MOD_ORDER = ["Super", "Ctrl", "Alt", "Shift"]

KEYS = {
    "return": "Enter", "minus": "-", "plus": "+", "equal": "=", "space": "Space",
    "slash": "/", "comma": ",", "period": ".", "bracketleft": "[",
    "bracketright": "]", "page_down": "Page Down", "page_up": "Page Up",
    "backslash": "\\", "semicolon": ";", "apostrophe": "'", "grave": "`",
}

# bindcode keycodes (X11 and xkb numbering) -> the key's name on the sheet.
KEYCODES = {"49": "`"}  # the key above Tab

# The xkb keysym of a bindcode keycode, for bindings.txt.
KEYSYMS = {"49": "grave"}

# niri spells a keysym with a capital first letter; these xkb names are lower
# case ("Slash" in niri is the keysym "slash").
NIRI_LOWER = {
    "slash", "comma", "period", "minus", "plus", "equal", "space", "grave",
    "backslash", "semicolon", "apostrophe", "bracketleft", "bracketright",
    "asterisk", "at", "colon", "less", "greater", "question", "underscore",
    "exclam", "quotedbl", "numbersign", "dollar", "percent", "ampersand",
    "parenleft", "parenright", "bar", "asciitilde", "braceleft", "braceright",
}

HELP_RE = re.compile(r"^\s*(?:#|//)\s*help(-section|-row|\+)?:\s*(.*?)\s*$")


class Error(Exception):
    pass


def norm_combo(combo):
    """'Mod+Shift+Slash' -> (('Super', 'Shift'), '/')."""
    parts = combo.split("+")
    mods = []
    for p in parts[:-1]:
        m = MODS.get(p.lower())
        if m is None:
            raise Error("unknown modifier %r in %r" % (p, combo))
        if m not in mods:
            mods.append(m)
    mods.sort(key=MOD_ORDER.index)
    key = parts[-1]
    if not key:
        raise Error("empty key in %r" % combo)
    key = KEYS.get(key.lower(), key)
    if len(key) == 1:
        key = key.upper()
    return tuple(mods), key


# Keysyms with two xkb names: the page's capture writes the first
# (Prior, Next), and niri's config may spell them Page_Up and Page_Down.
KEY_ALIASES = {"page_up": "Prior", "page_down": "Next", "prior": "Prior", "next": "Next"}


def canonical(mods, key, niri=False):
    """Modifiers and keysym -> 'Super+Shift+q': Super, Ctrl, Alt, Shift order,
    xkb keysym spelling, a single letter in lower case."""
    out = []
    for m in mods:
        c = MODS.get(m.lower())
        if c is None:
            raise Error("unknown modifier %r" % m)
        if c not in out:
            out.append(c)
    out.sort(key=MOD_ORDER.index)
    if len(key) == 1:
        key = key.lower()
    elif key.lower() in KEY_ALIASES:
        key = KEY_ALIASES[key.lower()]
    elif niri and key.lower() in NIRI_LOWER:
        key = key.lower()
    return "+".join(out + [key])


def split_combo(combo):
    parts = combo.split("+")
    if not parts[-1] and len(parts) > 1:   # a literal "+" key: 'Mod++'
        parts = parts[:-2] + ["+"]
    return parts[:-1], parts[-1]


class Collector:
    """Turns config lines, in order, into (section, desc, mods, key) rows."""

    def __init__(self):
        self.section = "Basics"
        self.pending = None      # (description, run)
        self.rows = []           # (section, description, mods, key)
        self.literal = []        # (section, keys, description)

    def reset(self):
        self.pending = None

    def comment(self, line):
        """Feed a comment line; any comment ends the previous description."""
        m = HELP_RE.match(line)
        if not m:
            self.reset()
            return
        kind, text = m.groups()
        if kind == "-section":
            self.section = text
            self.reset()
        elif kind == "-row":
            f = [x.strip() for x in text.split("|")]
            if len(f) != 3 or not all(f):
                raise Error("help-row needs 'Section | Keys | Description': %r" % line)
            self.literal.append(tuple(f))
            self.reset()
        else:
            if not text:
                raise Error("empty help text: %r" % line)
            self.pending = (text, kind == "+")

    def binding(self, combo):
        if self.pending is None:
            return
        desc, run = self.pending
        mods, key = norm_combo(combo)
        self.rows.append((self.section, desc, mods, key))
        if not run:
            self.reset()


def parse_i3(paths, bindings=None):
    """sway and i3 share the syntax: set, bindsym, comments, blocks.

    bindings, a set, collects the canonical combo of every binding outside a
    block (mode, bar), documented or not."""
    lines = []
    for p in paths:
        with open(p, encoding="utf-8") as f:
            lines += f.read().splitlines()
    variables = {}
    for line in lines:
        m = re.match(r"^\s*set\s+(\$\w+)\s+(\S.*?)\s*$", line)
        if m:
            variables[m.group(1)] = m.group(2)

    def expand(s):
        # Longest names first, so $ws10 is not read as $ws1 then "0".
        for name in sorted(variables, key=len, reverse=True):
            s = s.replace(name, variables[name])
        return s

    c = Collector()
    depth = 0
    for line in lines:
        s = line.strip()
        if not s:
            c.reset()
        elif s.startswith("#"):
            c.comment(s)
        elif s == "}":
            depth = max(0, depth - 1)
            c.reset()
        elif s.endswith("{"):
            depth += 1
            c.reset()
        else:
            m = re.match(r"^(bindsym|bindcode)\s+((?:--\S+\s+)*)(\S+)\s", s + " ")
            if m:
                combo = expand(m.group(3))
                if m.group(1) == "bindcode":
                    mods, _, code = combo.rpartition("+")
                    if code not in KEYCODES:
                        raise Error("bindcode %r: add keycode %s to KEYCODES" % (combo, code))
                    combo = (mods + "+" if mods else "") + KEYCODES[code]
                if bindings is not None and depth == 0:
                    mods, key = split_combo(combo)
                    if m.group(1) == "bindcode":
                        key = KEYSYMS[code]
                    bindings.add(canonical(mods, key))
                c.binding(combo)
            else:
                c.reset()
    return c


def parse_niri(path, bindings=None):
    with open(path, encoding="utf-8") as f:
        lines = f.read().splitlines()
    c = Collector()
    inside = False
    depth = 0
    for line in lines:
        s = line.strip()
        if not inside:
            inside = bool(re.match(r"^binds\s*\{", line))
            continue
        if line.startswith("}"):
            break
        if depth > 0:           # inside a bind's own block
            depth += s.count("{") - s.count("}")
            continue
        if s and not s.startswith("//"):
            depth = max(0, s.count("{") - s.count("}"))
            if bindings is not None:
                mods, key = split_combo(s.split()[0])
                bindings.add(canonical(mods, key, niri=True))
        if not s:
            c.reset()
        elif s.startswith("//"):
            c.comment(s)
        else:
            c.binding(s.split()[0])
    return c


def parse_cosmic(path, dockerfile):
    with open(dockerfile, encoding="utf-8") as f:
        docker = f.read()
    rows = []
    with open(path, encoding="utf-8") as f:
        for n, line in enumerate(f, 1):
            line = line.rstrip("\n")
            if not line.strip() or line.lstrip().startswith("#"):
                continue
            needle = None
            if " @ " in line:
                line, needle = line.split(" @ ", 1)
            fields = [x.strip() for x in line.split("|")]
            if len(fields) != 3 or not all(fields):
                raise Error("%s:%d: want 'Section | Keys | Description'" % (path, n))
            if needle is not None and needle.strip() not in docker:
                raise Error(
                    "%s:%d: the Dockerfile no longer contains %r; "
                    "update the Dockerfile override or this line"
                    % (path, n, needle.strip()))
            rows.append(tuple(fields))
    return rows


def compress(keys):
    """Join the keys of one modifier set: 1 ... 9, arrows, H J K L, A / B."""
    keys = list(dict.fromkeys(keys))
    if len(keys) >= 3 and all(len(k) == 1 and k.isdigit() for k in keys):
        return ["%s ... %s" % (keys[0], keys[-1])]
    out = []
    if {"Left", "Right", "Up", "Down"} <= set(keys):
        keys = [k for k in keys if k not in ("Left", "Right", "Up", "Down")]
        out.append("arrows")
    if {"H", "J", "K", "L"} <= set(keys):
        keys = [k for k in keys if k not in ("H", "J", "K", "L")]
        out.append("H J K L")
    out.sort(key=lambda t: t != "arrows")
    return out + keys


def keys_text(entries):
    """entries: [(mods, key)] of one description -> 'Super + Left / H'."""
    groups = {}
    for mods, key in entries:
        groups.setdefault(mods, []).append(key)
    parts = []
    for mods, keys in groups.items():
        parts.append(" + ".join(list(mods) + [" / ".join(compress(keys))]))
    return " / ".join(parts)


def sheet(source):
    """A Collector, or a list of (section, keys, desc) -> sheet text."""
    if isinstance(source, Collector):
        merged = {}
        for section, desc, mods, key in source.rows:
            merged.setdefault((section, desc), []).append((mods, key))
        rows = [(s, keys_text(e), d) for (s, d), e in merged.items()]
        rows += source.literal
    else:
        rows = list(source)
    names = sorted({r[0] for r in rows},
                   key=lambda s: (SECTIONS.index(s) if s in SECTIONS else len(SECTIONS), s))
    out = ["# Generated by tools/gen-shortcuts.py from the variant's config. Do not edit.",
           "# Columns: section, keys, description."]
    for s in names:
        out += ["%s\t%s\t%s" % r for r in rows if r[0] == s]
    return "\n".join(out) + "\n"


def bindings_text(found):
    return ("# Generated by tools/gen-shortcuts.py from the variant's config. Do not edit.\n"
            "# Every key combination the desktop binds, one per line.\n"
            + "".join(c + "\n" for c in sorted(found)))


def variants(root):
    """name -> function returning (sheet text, bindings text or None)."""
    def i3like(name, cfg):
        d = os.path.join(root, "rootfs", name, "etc", cfg)
        paths = [os.path.join(d, "config")] + sorted(glob.glob(os.path.join(d, "config.d", "*")))

        def build():
            found = set()
            return sheet(parse_i3(paths, found)), bindings_text(found)
        return build

    def niri():
        found = set()
        c = parse_niri(os.path.join(root, "rootfs/niri/etc/niri/config.kdl"), found)
        return sheet(c), bindings_text(found)

    return {
        "sway": i3like("sway", "sway"),
        "i3": i3like("i3", "i3"),
        "niri": niri,
        "cosmic": lambda: (sheet(parse_cosmic(
            os.path.join(root, "tools/shortcuts-cosmic.txt"),
            os.path.join(root, "Dockerfile"))), None),
    }


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--check", action="store_true",
                    help="write nothing; exit 1 if a committed sheet is stale")
    ap.add_argument("--root", default=ROOT, help="repository root")
    args = ap.parse_args(argv)

    stale = []
    for name, build in variants(args.root).items():
        try:
            text, bind = build()
        except (Error, OSError) as e:
            print("gen-shortcuts: %s: %s" % (name, e), file=sys.stderr)
            return 1
        if not [l for l in text.splitlines() if not l.startswith("#")]:
            print("gen-shortcuts: %s: no documented bindings found" % name, file=sys.stderr)
            return 1
        outputs = [(OUT, text)]
        if bind is not None:
            outputs.append((BINDINGS_OUT, bind))
        for rel, want in outputs:
            path = os.path.join(args.root, "rootfs", name, rel)
            try:
                with open(path, encoding="utf-8") as f:
                    old = f.read()
            except FileNotFoundError:
                old = None
            if old == want:
                continue
            if args.check:
                stale.append(path)
            else:
                os.makedirs(os.path.dirname(path), exist_ok=True)
                with open(path, "w", encoding="utf-8") as f:
                    f.write(want)
                print("wrote", os.path.relpath(path, args.root))
    if stale:
        for p in stale:
            print("stale: %s" % os.path.relpath(p, args.root), file=sys.stderr)
        print("Run: python3 tools/gen-shortcuts.py", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
