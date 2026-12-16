#!/usr/bin/env python3
"""Capture the README / docs screenshots of the chatvault TUI from `chatvault demo`.

The demo builds a small made-up vault in a temporary folder (one WeChat and one
QQ account, six chats) and never reads WeChat, QQ or your own vault, so every
picture this script makes is free of real data.

How it works, using the Python 3 standard library only:

  1. starts `./bin/chatvault demo --lang <zh|en> --no-tour` in a real
     pseudo-terminal at a fixed size (116x30 by default),
  2. answers the terminal queries Bubble Tea makes (the background color query
     decides the TUI's dark or light palette),
  3. presses the keys of each scene (1 Curate, 2 Chats, 5 Search, 7 Storage, ...)
     and waits until the screen stops changing,
  4. replays the program's output through a small VT/ANSI emulator, and
  5. draws the resulting cell grid as an SVG "terminal window" in a dark and a
     light theme, with box-drawing borders drawn as vector lines.

PNG files are made from the SVGs when a converter is installed
(rsvg-convert, ImageMagick's `magick`, or macOS `qlmanage` as a last resort);
`--gif` also renders the guided tour as an animated GIF with ImageMagick.

Regenerate every README / docs visual in one command, from the repo root:

    make build && python3 scripts/capture-screenshots.py

Output (docs/assets/, Chinese UI as the primary set, English in docs/assets/en/):

    tui-<scene>-dark.svg / tui-<scene>-light.svg   (+ .png when a converter exists)
    demo-tour.gif                                  (with --gif and ImageMagick, first --theme)

Images are generated artifacts: review them before committing, and keep large
binaries out of commits unless they are meant to ship with the README.
"""

from __future__ import annotations

import argparse
import codecs
import copy
import errno
import os
import select
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unicodedata
from dataclasses import dataclass, field
from pathlib import Path
from typing import Optional
from xml.sax.saxutils import escape

REPO = Path(__file__).resolve().parent.parent

# ---------------------------------------------------------------------------
# Scenes: what to press, and what to call the picture.
# ---------------------------------------------------------------------------

# Key names understood in scene scripts.
KEYS = {
    "enter": b"\r",
    "esc": b"\x1b",
    "tab": b"\t",
    "space": b" ",
    "up": b"\x1b[A",
    "down": b"\x1b[B",
    "right": b"\x1b[C",
    "left": b"\x1b[D",
    "ctrl+k": b"\x0b",
    "backspace": b"\x7f",
}

# The search word the demo vault's messages contain, per data language
# (the same word the guided tour searches for).
SEARCH_TERM = {"zh": "清单", "en": "checklist"}


@dataclass
class Scene:
    name: str
    steps: list  # str (literal text or a KEYS name in <angle brackets>) or float (pause, s)
    note: str = ""


def scenes_for(lang: str) -> list[Scene]:
    term = SEARCH_TERM[lang]
    # Order matters: the status line survives a tab switch, so the scenes that
    # leave one (Curate's space, I) run after the clean ones.
    return [
        Scene("chats", ["2", 0.3, "<down>"], "2 Chats: list + live preview"),
        # Search focuses its input on open: type the word, then step into the hits.
        Scene("search", ["5", 0.3, term, 0.8, "<down>"], "5 Search across WeChat and QQ"),
        Scene("storage", ["7", 0.3], "7 Storage hub"),
        # Curate's cursor starts on the first chat, which is off. space turns it
        # on, so the picture shows the "to sync (press s)" summary, the account
        # pill's pending count and the Details card of a chat waiting to sync.
        Scene("curate", ["1", 0.3, "<space>"], "1 Curate: pick the chats that sync"),
        # I toggles the quiet / detailed hints; its own status replaces Curate's.
        Scene("chats-detailed", ["2", "I", 0.3], "2 Chats with detailed hints (I)"),
    ]


# Restore the default (quiet) hints before the next scene when a scene toggled them.
SCENE_RESET = {"chats-detailed": ["I"]}

# ---------------------------------------------------------------------------
# Themes for the SVG frame and the default / ANSI colors.
# ---------------------------------------------------------------------------

THEMES = {
    "dark": {
        "osc_bg": "rgb:0d0d/1111/1717",
        "osc_fg": "rgb:e6e6/eded/f3f3",
        "bg": "#0d1117",
        "fg": "#e6edf3",
        "chrome": "#161b22",
        "chrome_border": "#30363d",
        "title": "#8b949e",
        "ansi": [
            "#484f58", "#ff7b72", "#3fb950", "#d29922", "#58a6ff", "#bc8cff", "#39c5cf", "#b1bac4",
            "#6e7681", "#ffa198", "#56d364", "#e3b341", "#79c0ff", "#d2a8ff", "#56d4dd", "#ffffff",
        ],
    },
    "light": {
        "osc_bg": "rgb:ffff/ffff/ffff",
        "osc_fg": "rgb:1f1f/2323/2828",
        "bg": "#ffffff",
        "fg": "#1f2328",
        "chrome": "#f6f8fa",
        "chrome_border": "#d0d7de",
        "title": "#656d76",
        "ansi": [
            "#24292f", "#cf222e", "#116329", "#4d2d00", "#0969da", "#8250df", "#1b7c83", "#6e7781",
            "#57606a", "#a40e26", "#1a7f37", "#633c01", "#218bff", "#a475f9", "#3192aa", "#8c959f",
        ],
    },
}

FONT_FAMILY = (
    "ui-monospace, 'SF Mono', SFMono-Regular, Menlo, Monaco, 'Cascadia Mono', "
    "'JetBrains Mono', 'DejaVu Sans Mono', 'PingFang SC', 'Hiragino Sans GB', "
    "'Noto Sans Mono CJK SC', 'Noto Sans CJK SC', 'Apple Color Emoji', 'Noto Color Emoji', monospace"
)

# ---------------------------------------------------------------------------
# A small VT100 / xterm emulator: enough of it for Bubble Tea v2's renderer.
# ---------------------------------------------------------------------------


def char_width(ch: str) -> int:
    if not ch:
        return 0
    o = ord(ch)
    if o < 32 or 0x7F <= o < 0xA0:
        return 0
    if unicodedata.combining(ch) or o in (0x200B, 0x200C, 0x200D, 0xFE0F, 0xFE0E):
        return 0
    if unicodedata.east_asian_width(ch) in ("W", "F"):
        return 2
    return 1


@dataclass
class Style:
    fg: Optional[tuple] = None  # None (default), ("i", n) or ("rgb", "#rrggbb")
    bg: Optional[tuple] = None
    bold: bool = False
    faint: bool = False
    italic: bool = False
    underline: bool = False
    strike: bool = False
    reverse: bool = False

    def key(self) -> tuple:
        return (self.fg, self.bg, self.bold, self.faint, self.italic, self.underline, self.strike, self.reverse)


@dataclass
class Cell:
    ch: str = " "
    style: Style = field(default_factory=Style)
    wide_tail: bool = False  # the right half of a double-width character


class Screen:
    def __init__(self, cols: int, rows: int):
        self.cols, self.rows = cols, rows
        self.style = Style()
        self.reset_grid()
        self.x = self.y = 0
        self.saved = (0, 0, Style())
        self.top, self.bottom = 0, rows - 1
        self.pending_wrap = False
        self.state = "ground"
        self.seq = ""
        self.decoder = codecs.getincrementaldecoder("utf-8")("replace")
        self.replies: list[bytes] = []  # filled by queries; the driver answers them
        self.osc_colors = {"10": "", "11": ""}

    def reset_grid(self):
        self.grid = [[Cell() for _ in range(self.cols)] for _ in range(self.rows)]

    def blank(self) -> Cell:
        # Erased cells keep the current background (xterm's BCE).
        return Cell(" ", Style(bg=self.style.bg))

    # -- input ---------------------------------------------------------------

    def feed(self, data: bytes):
        for ch in self.decoder.decode(data):
            self._put(ch)

    def _put(self, ch: str):
        st = self.state
        if st == "ground":
            if ch == "\x1b":
                self.state, self.seq = "esc", ""
            elif ch < " " or ch == "\x7f":
                self._control(ch)
            else:
                self._print(ch)
        elif st == "esc":
            if ch == "[":
                self.state, self.seq = "csi", ""
            elif ch == "]":
                self.state, self.seq = "osc", ""
            elif ch in "PX^_":
                self.state, self.seq = "str", ""
            elif ch in "()*+#%":
                self.state = "esc_arg"
            else:
                self._esc(ch)
                self.state = "ground"
        elif st == "esc_arg":
            self.state = "ground"
        elif st == "csi":
            if "@" <= ch <= "~":
                self._csi(self.seq, ch)
                self.state = "ground"
            elif ch == "\x1b":
                self.state = "esc"
            else:
                self.seq += ch
        elif st in ("osc", "str"):
            if ch == "\x07":
                if st == "osc":
                    self._osc(self.seq)
                self.state = "ground"
            elif ch == "\x1b":
                self.state = st + "_esc"
            else:
                self.seq += ch
        elif st in ("osc_esc", "str_esc"):
            if st == "osc_esc":
                self._osc(self.seq)
            self.state = "ground"
            if ch != "\\":
                self._put(ch)

    def _control(self, ch: str):
        if ch == "\r":
            self.x, self.pending_wrap = 0, False
        elif ch in "\n\x0b\x0c":
            self._linefeed()
        elif ch == "\b":
            self.x, self.pending_wrap = max(0, self.x - 1), False
        elif ch == "\t":
            self.x = min(self.cols - 1, (self.x // 8 + 1) * 8)

    def _linefeed(self):
        self.pending_wrap = False
        if self.y == self.bottom:
            self._scroll_up(1)
        elif self.y < self.rows - 1:
            self.y += 1

    def _print(self, ch: str):
        w = char_width(ch)
        if w == 0:
            # Combining marks join the previous cell; other zero-width runes are dropped.
            if unicodedata.combining(ch) and self.x > 0:
                self.grid[self.y][self.x - 1].ch += ch
            return
        if self.pending_wrap:
            self.x = 0
            self._linefeed()
        if w == 2 and self.x == self.cols - 1:
            self.grid[self.y][self.x] = self.blank()
            self.x = 0
            self._linefeed()
        row = self.grid[self.y]
        self._clear_wide(self.y, self.x)
        row[self.x] = Cell(ch, copy.copy(self.style))
        if w == 2:
            self._clear_wide(self.y, self.x + 1)
            row[self.x + 1] = Cell("", copy.copy(self.style), wide_tail=True)
        if self.x + w >= self.cols:
            self.x = self.cols - 1
            self.pending_wrap = True
        else:
            self.x += w

    def _clear_wide(self, y: int, x: int):
        # Overwriting half of a wide character blanks its other half.
        row = self.grid[y]
        if x >= self.cols:
            return
        if row[x].wide_tail and x > 0:
            row[x - 1] = Cell(" ", row[x - 1].style)
        if x + 1 < self.cols and row[x + 1].wide_tail:
            row[x + 1] = Cell(" ", row[x + 1].style)

    def _esc(self, ch: str):
        if ch == "7":
            self.saved = (self.x, self.y, copy.copy(self.style))
        elif ch == "8":
            self.x, self.y, s = self.saved
            self.style = copy.copy(s)
        elif ch == "D":
            self._linefeed()
        elif ch == "E":
            self.x = 0
            self._linefeed()
        elif ch == "M":
            if self.y == self.top:
                self._scroll_down(1)
            elif self.y > 0:
                self.y -= 1
        elif ch == "c":
            self.__init__(self.cols, self.rows)

    def _osc(self, s: str):
        num, _, arg = s.partition(";")
        if num in ("10", "11") and arg == "?":
            self.replies.append(("osc", num))

    def _csi(self, seq: str, final: str):
        private = ""
        if seq and seq[0] in "?<>=":
            private, seq = seq[0], seq[1:]
        inter = ""
        while seq and seq[-1] in " !\"#$%&'()*+,-./":
            inter, seq = seq[-1] + inter, seq[:-1]
        raw = [p for p in seq.split(";")] if seq else []

        def n(i: int, default: int = 1) -> int:
            try:
                v = int(raw[i].split(":")[0]) if i < len(raw) and raw[i] != "" else default
            except ValueError:
                v = default
            return v if v != 0 or default == 0 else default

        if inter:
            if final == "p" and inter == "$":  # DECRQM: say "not recognized"
                self.replies.append(("csi", f"\x1b[{private}{n(0, 0)};0$y"))
            return
        if private == "?":
            if final in "hl" and any(p in ("47", "1047", "1049") for p in raw):
                self.reset_grid()  # alternate screen: start (or leave) on a clean grid
            elif final == "u":  # kitty keyboard query: report no flags
                self.replies.append(("csi", "\x1b[?0u"))
            return
        if private:  # "<", ">" or "=" (xterm extensions)
            if final == "c" and private == ">":
                self.replies.append(("csi", "\x1b[>0;0;0c"))
            return

        self.pending_wrap = False
        if final == "m":
            self._sgr(seq)
        elif final in "Hf":
            self.y = min(self.rows - 1, n(0) - 1)
            self.x = min(self.cols - 1, n(1) - 1)
        elif final == "A":
            self.y = max(0, self.y - n(0))
        elif final in "Be":
            self.y = min(self.rows - 1, self.y + n(0))
        elif final in "Ca":
            self.x = min(self.cols - 1, self.x + n(0))
        elif final == "D":
            self.x = max(0, self.x - n(0))
        elif final == "I":  # CHT: cursor forward n tab stops
            for _ in range(n(0)):
                self.x = min(self.cols - 1, (self.x // 8 + 1) * 8)
        elif final == "Z":  # CBT: cursor backward n tab stops
            for _ in range(n(0)):
                if self.x > 0:
                    self.x = ((self.x - 1) // 8) * 8
        elif final == "E":
            self.x, self.y = 0, min(self.rows - 1, self.y + n(0))
        elif final == "F":
            self.x, self.y = 0, max(0, self.y - n(0))
        elif final in "G`":
            self.x = min(self.cols - 1, n(0) - 1)
        elif final == "d":
            self.y = min(self.rows - 1, n(0) - 1)
        elif final == "J":
            self._erase_display(n(0, 0))
        elif final == "K":
            self._erase_line(n(0, 0))
        elif final == "X":
            for i in range(self.x, min(self.cols, self.x + n(0))):
                self.grid[self.y][i] = self.blank()
        elif final == "P":
            row = self.grid[self.y]
            k = min(n(0), self.cols - self.x)
            del row[self.x:self.x + k]
            row.extend(self.blank() for _ in range(k))
        elif final == "@":
            row = self.grid[self.y]
            k = min(n(0), self.cols - self.x)
            for _ in range(k):
                row.insert(self.x, self.blank())
            del row[self.cols:]
        elif final == "L":
            if self.top <= self.y <= self.bottom:
                for _ in range(min(n(0), self.bottom - self.y + 1)):
                    del self.grid[self.bottom]
                    self.grid.insert(self.y, [self.blank() for _ in range(self.cols)])
        elif final == "M":
            if self.top <= self.y <= self.bottom:
                for _ in range(min(n(0), self.bottom - self.y + 1)):
                    del self.grid[self.y]
                    self.grid.insert(self.bottom, [self.blank() for _ in range(self.cols)])
        elif final == "S":
            self._scroll_up(n(0))
        elif final == "T":
            self._scroll_down(n(0))
        elif final == "b":  # REP: repeat the last printed character
            prev = self.grid[self.y][self.x - 1].ch if self.x > 0 else " "
            for _ in range(n(0)):
                self._print(prev or " ")
        elif final == "r":
            self.top = n(0) - 1
            self.bottom = (n(1, self.rows) or self.rows) - 1
            if self.top >= self.bottom:
                self.top, self.bottom = 0, self.rows - 1
            self.x = self.y = 0
        elif final == "s":
            self.saved = (self.x, self.y, copy.copy(self.style))
        elif final == "u":
            self.x, self.y, s = self.saved
            self.style = copy.copy(s)
        elif final == "n" and n(0, 0) == 6:
            self.replies.append(("csi", f"\x1b[{self.y + 1};{self.x + 1}R"))
        elif final == "c":
            self.replies.append(("csi", "\x1b[?62;22c"))

    def _erase_line(self, mode: int):
        row = self.grid[self.y]
        rng = {0: range(self.x, self.cols), 1: range(0, self.x + 1), 2: range(self.cols)}.get(mode, range(0))
        for i in rng:
            row[i] = self.blank()

    def _erase_display(self, mode: int):
        if mode == 0:
            self._erase_line(0)
            rows = range(self.y + 1, self.rows)
        elif mode == 1:
            self._erase_line(1)
            rows = range(0, self.y)
        else:
            rows = range(self.rows)
        for y in rows:
            self.grid[y] = [self.blank() for _ in range(self.cols)]

    def _scroll_up(self, k: int):
        for _ in range(min(k, self.bottom - self.top + 1)):
            del self.grid[self.top]
            self.grid.insert(self.bottom, [self.blank() for _ in range(self.cols)])

    def _scroll_down(self, k: int):
        for _ in range(min(k, self.bottom - self.top + 1)):
            del self.grid[self.bottom]
            self.grid.insert(self.top, [self.blank() for _ in range(self.cols)])

    def _sgr(self, seq: str):
        params = seq.split(";") if seq else ["0"]
        s = self.style
        i = 0

        def color(parts: list, i: int):
            # Returns (color, next index). Handles 38;5;n, 38;2;r;g;b and colon forms.
            head = parts[i]
            if ":" in head:
                sub = head.split(":")
                if len(sub) >= 3 and sub[1] == "5":
                    return ("i", int(sub[2] or 0)), i + 1
                if len(sub) >= 5 and sub[1] == "2":
                    rgb = [int(v or 0) for v in sub[-3:]]
                    return ("rgb", "#%02x%02x%02x" % tuple(rgb)), i + 1
                return None, i + 1
            if i + 1 < len(parts) and parts[i + 1] == "5" and i + 2 < len(parts):
                return ("i", int(parts[i + 2] or 0)), i + 3
            if i + 1 < len(parts) and parts[i + 1] == "2" and i + 4 < len(parts):
                rgb = [int(v or 0) for v in parts[i + 2:i + 5]]
                return ("rgb", "#%02x%02x%02x" % tuple(rgb)), i + 5
            return None, len(parts)

        while i < len(params):
            p = params[i]
            code = p.split(":")[0]
            try:
                c = int(code) if code else 0
            except ValueError:
                i += 1
                continue
            if c == 0:
                s = Style()
            elif c == 1:
                s.bold = True
            elif c == 2:
                s.faint = True
            elif c == 3:
                s.italic = True
            elif c == 4:
                s.underline = p != "4:0"
            elif c == 7:
                s.reverse = True
            elif c == 9:
                s.strike = True
            elif c == 22:
                s.bold = s.faint = False
            elif c == 23:
                s.italic = False
            elif c == 24:
                s.underline = False
            elif c == 27:
                s.reverse = False
            elif c == 29:
                s.strike = False
            elif 30 <= c <= 37:
                s.fg = ("i", c - 30)
            elif 90 <= c <= 97:
                s.fg = ("i", c - 90 + 8)
            elif 40 <= c <= 47:
                s.bg = ("i", c - 40)
            elif 100 <= c <= 107:
                s.bg = ("i", c - 100 + 8)
            elif c == 39:
                s.fg = None
            elif c == 49:
                s.bg = None
            elif c in (38, 48, 58):
                col, i = color(params, i)
                if c == 38:
                    s.fg = col
                elif c == 48:
                    s.bg = col
                continue
            i += 1
        self.style = s

    def snapshot(self) -> list:
        return copy.deepcopy(self.grid)

    def text(self) -> str:
        return "\n".join("".join(c.ch for c in row if not c.wide_tail).rstrip() for row in self.grid)


# ---------------------------------------------------------------------------
# Driving the demo in a pseudo-terminal.
# ---------------------------------------------------------------------------


class Session:
    def __init__(self, argv: list, cols: int, rows: int, theme: str, env_extra: dict):
        import fcntl
        import pty
        import struct
        import termios

        self.screen = Screen(cols, rows)
        self.theme = THEMES[theme]
        self.log = bytearray()
        env = dict(os.environ)
        for k in ("NO_COLOR", "CHATVAULT_LANG", "CHATVAULT_HOME", "TMUX", "STY"):
            env.pop(k, None)
        env.update({"TERM": "xterm-256color", "COLORTERM": "truecolor", "LANG": "en_US.UTF-8",
                    "LC_ALL": "en_US.UTF-8", "COLUMNS": str(cols), "LINES": str(rows)})
        env.update(env_extra)
        self.pid, self.fd = pty.fork()
        if self.pid == 0:  # child
            try:
                fcntl.ioctl(sys.stdout.fileno(), termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
                os.execve(argv[0], argv, env)
            except Exception as e:  # pragma: no cover - reported via the PTY
                os.write(2, f"exec {argv[0]}: {e}\n".encode())
            os._exit(127)
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
        self.alive = True

    def _answer(self):
        for kind, q in self.screen.replies:
            if kind == "osc":
                color = self.theme["osc_bg"] if q == "11" else self.theme["osc_fg"]
                out = f"\x1b]{q};{color}\x1b\\"
            else:
                out = q
            try:
                os.write(self.fd, out.encode())
            except OSError:
                pass
        self.screen.replies.clear()

    def pump(self, quiet: float = 0.5, timeout: float = 8.0) -> bool:
        """Reads output until none arrives for `quiet` seconds (or `timeout`). True if it settled."""
        start = last = time.monotonic()
        while self.alive:
            now = time.monotonic()
            if now - last >= quiet:
                return True
            if now - start >= timeout:
                return False
            r, _, _ = select.select([self.fd], [], [], 0.03)
            if not r:
                continue
            try:
                data = os.read(self.fd, 1 << 16)
            except OSError as e:
                if e.errno in (errno.EIO, errno.EBADF):
                    self.alive = False
                    break
                raise
            if not data:
                self.alive = False
                break
            self.log += data
            self.screen.feed(data)
            self._answer()
            last = time.monotonic()
        return False

    def send(self, step):
        if isinstance(step, (int, float)):
            self.pump(quiet=step, timeout=max(step, 0.05) + 2)
            return
        if step.startswith("<") and step.endswith(">") and step[1:-1] in KEYS:
            data = KEYS[step[1:-1]]
        else:
            data = step.encode()
        os.write(self.fd, data)
        time.sleep(0.05)

    def close(self):
        if not self.alive:
            self._reap()
            return
        for keys in (b"\x1b", b"q", b"\x03"):
            try:
                os.write(self.fd, keys)
            except OSError:
                break
            self.pump(quiet=0.3, timeout=1.5)
            if self._reap(block=False):
                return
        try:
            os.kill(self.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        self._reap()

    def _reap(self, block: bool = True) -> bool:
        try:
            pid, _ = os.waitpid(self.pid, 0 if block else os.WNOHANG)
        except ChildProcessError:
            pid = self.pid
        if pid:
            self.alive = False
            try:
                os.close(self.fd)
            except OSError:
                pass
            return True
        return False


# ---------------------------------------------------------------------------
# Rendering a cell grid as SVG.
# ---------------------------------------------------------------------------

CELL_W, CELL_H, FONT_SIZE = 8.4, 18.0, 14.0
PAD, BAR = 18.0, 34.0


def xterm256(n: int, theme: dict) -> str:
    if n < 16:
        return theme["ansi"][n]
    if n < 232:
        n -= 16
        steps = [0, 95, 135, 175, 215, 255]
        return "#%02x%02x%02x" % (steps[n // 36], steps[(n // 6) % 6], steps[n % 6])
    v = 8 + (n - 232) * 10
    return "#%02x%02x%02x" % (v, v, v)


def resolve(col: Optional[tuple], theme: dict, default: str) -> str:
    if col is None:
        return default
    if col[0] == "i":
        return xterm256(col[1], theme)
    return col[1]


# Box drawing: (up, down, left, right, heavy, rounded corner).
BOX = {}
for chars, dirs in (
    ("─━", (0, 0, 1, 1)), ("│┃", (1, 1, 0, 0)),
    ("┌┏╭", (0, 1, 0, 1)), ("┐┓╮", (0, 1, 1, 0)), ("└┗╰", (1, 0, 0, 1)), ("┘┛╯", (1, 0, 1, 0)),
    ("├┣", (1, 1, 0, 1)), ("┤┫", (1, 1, 1, 0)), ("┬┳", (0, 1, 1, 1)), ("┴┻", (1, 0, 1, 1)),
    ("┼╋", (1, 1, 1, 1)), ("╴", (0, 0, 1, 0)), ("╶", (0, 0, 0, 1)), ("╵", (1, 0, 0, 0)), ("╷", (0, 1, 0, 0)),
):
    for ch in chars:
        BOX[ch] = (*dirs, ch in "━┃┏┓┗┛┣┫┳┻╋", ch in "╭╮╰╯")


def box_path(ch: str, x: float, y: float) -> tuple[str, float]:
    up, down, left, right, heavy, rounded = BOX[ch]
    cx, cy = x + CELL_W / 2, y + CELL_H / 2
    x1, y1 = x + CELL_W, y + CELL_H
    if rounded:
        r = min(CELL_W, CELL_H) / 2
        sx = x if left else x1
        sy = y if up else y1
        ex_dx = -1 if left else 1
        ey_dy = -1 if up else 1
        # From the vertical edge to the horizontal edge, curving through the center.
        return (f"M{cx:.1f} {sy:.1f}L{cx:.1f} {cy + ey_dy * r:.1f}"
                f"Q{cx:.1f} {cy:.1f} {cx + ex_dx * r:.1f} {cy:.1f}L{sx:.1f} {cy:.1f}", 1.0)
    d = []
    if left or right:
        d.append(f"M{x if left else cx:.1f} {cy:.1f}H{x1 if right else cx:.1f}")
    if up or down:
        d.append(f"M{cx:.1f} {y if up else cy:.1f}V{y1 if down else cy:.1f}")
    return "".join(d), 2.0 if heavy else 1.0


def render_svg(grid: list, theme_name: str, title: str) -> str:
    th = THEMES[theme_name]
    rows, cols = len(grid), len(grid[0])
    width = PAD * 2 + cols * CELL_W
    height = BAR + PAD + rows * CELL_H
    ox, oy = PAD, BAR + PAD / 2
    out = [
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{width:.0f}" height="{height:.0f}" '
        f'viewBox="0 0 {width:.1f} {height:.1f}" role="img" aria-label="{escape(title)}">',
        f"<title>{escape(title)}</title>",
        f'<rect x="0.5" y="0.5" width="{width - 1:.1f}" height="{height - 1:.1f}" rx="10" '
        f'fill="{th["bg"]}" stroke="{th["chrome_border"]}"/>',
        f'<path d="M0.5 {BAR}V10.5A10 10 0 0 1 10.5 0.5H{width - 10.5:.1f}A10 10 0 0 1 {width - 0.5:.1f} 10.5V{BAR}Z" '
        f'fill="{th["chrome"]}"/>',
        f'<line x1="0.5" y1="{BAR}" x2="{width - 0.5:.1f}" y2="{BAR}" stroke="{th["chrome_border"]}"/>',
    ]
    for i, c in enumerate(("#ff5f57", "#febc2e", "#28c840")):
        out.append(f'<circle cx="{20 + i * 20}" cy="{BAR / 2}" r="6" fill="{c}"/>')
    out.append(
        f'<text x="{width / 2:.1f}" y="{BAR / 2 + 4.5:.1f}" text-anchor="middle" font-family="{FONT_FAMILY}" '
        f'font-size="12" fill="{th["title"]}">{escape(title)}</text>'
    )

    def colors(st: Style) -> tuple[str, Optional[str]]:
        fg = resolve(st.fg, th, th["fg"])
        bg = resolve(st.bg, th, "") or None
        if st.reverse:
            fg, bg = (bg or th["bg"]), fg
        if st.bold and st.fg is not None and st.fg[0] == "i" and st.fg[1] < 8:
            fg = th["ansi"][st.fg[1] + 8]
        return fg, bg

    # Backgrounds, merged into runs per row.
    for y, row in enumerate(grid):
        x = 0
        while x < cols:
            _, bg = colors(row[x].style)
            if bg is None:
                x += 1
                continue
            start = x
            while x < cols and colors(row[x].style)[1] == bg:
                x += 1
            out.append(
                f'<rect x="{ox + start * CELL_W:.1f}" y="{oy + y * CELL_H:.1f}" width="{(x - start) * CELL_W:.1f}" '
                f'height="{CELL_H:.1f}" fill="{bg}"/>'
            )

    # Box drawing as vector strokes, grouped by color and weight.
    strokes: dict = {}
    for y, row in enumerate(grid):
        for x, cell in enumerate(row):
            if cell.ch in BOX:
                fg, _ = colors(cell.style)
                d, w = box_path(cell.ch, ox + x * CELL_W, oy + y * CELL_H)
                strokes.setdefault((fg, w), []).append(d)
    for (fg, w), ds in strokes.items():
        out.append(f'<path d="{"".join(ds)}" fill="none" stroke="{fg}" stroke-width="{w}" stroke-linecap="square"/>')

    # Text: runs of same-styled glyphs, each glyph placed on its own cell.
    out.append(f'<g font-family="{FONT_FAMILY}" font-size="{FONT_SIZE}" xml:space="preserve">')
    base = CELL_H * 0.75
    for y, row in enumerate(grid):
        x = 0
        while x < cols:
            cell = row[x]
            if cell.wide_tail or cell.ch in (" ", "") or cell.ch in BOX:
                x += 1
                continue
            key = cell.style.key()
            xs, chars = [], []
            while x < cols:
                c = row[x]
                if c.wide_tail:
                    x += 1
                    continue
                if c.ch in (" ", "") or c.ch in BOX or c.style.key() != key:
                    break
                w = char_width(c.ch[0])
                cx = ox + x * CELL_W
                if w == 2:  # centre a full-width glyph (about 1em) in its two cells
                    cx += (2 * CELL_W - FONT_SIZE) / 2
                xs.append(f"{cx:.1f}")
                chars.append(c.ch)
                x += max(w, 1)
            fg, _ = colors(cell.style)
            attrs = [f'fill="{fg}"']
            if cell.style.bold:
                attrs.append('font-weight="bold"')
            if cell.style.italic:
                attrs.append('font-style="italic"')
            if cell.style.faint:
                attrs.append('opacity="0.6"')
            deco = [d for d, on in (("underline", cell.style.underline), ("line-through", cell.style.strike)) if on]
            if deco:
                attrs.append(f'text-decoration="{" ".join(deco)}"')
            yv = f"{oy + y * CELL_H + base:.1f}"
            if any(char_width(c[0]) == 2 for c in chars):
                # Full-width glyphs (about 1em) are narrower than their two cells.
                # rsvg-convert uses only the first value of an x list and lays out
                # the rest at the font's own advance, which squeezes CJK runs and
                # leaves gaps after them in the PNGs, so give each glyph a tspan.
                spans = "".join(f'<tspan x="{xv}">{escape(c)}</tspan>' for c, xv in zip(chars, xs))
                out.append(f'<text y="{yv}" {" ".join(attrs)}>{spans}</text>')
                continue
            # One x per glyph (combining marks ride on their base glyph).
            text = "".join(chars)
            if any(len(c) > 1 for c in chars):
                xs = [xv for c, xv in zip(chars, xs) for _ in c]
            out.append(f'<text x="{" ".join(xs)}" y="{oy + y * CELL_H + base:.1f}" {" ".join(attrs)}>'
                       f"{escape(text)}</text>")
    out.append("</g></svg>")
    return "\n".join(out) + "\n"


# ---------------------------------------------------------------------------
# PNG / GIF conversion (optional, via tools that happen to be installed).
# ---------------------------------------------------------------------------


def png_converter() -> Optional[str]:
    for tool in ("rsvg-convert", "magick", "qlmanage"):
        if shutil.which(tool):
            return tool
    return None


def to_png(svg: Path, png: Path, tool: str, scale: int = 2) -> bool:
    if tool == "rsvg-convert":
        cmd = ["rsvg-convert", "-z", str(scale), "-o", str(png), str(svg)]
    elif tool == "magick":
        cmd = ["magick", "-background", "none", "-density", str(96 * scale), str(svg), str(png)]
    else:  # qlmanage writes <name>.svg.png into a folder; a last resort (WebKit thumbnailer)
        with tempfile.TemporaryDirectory() as d:
            r = subprocess.run(["qlmanage", "-t", "-s", "2400", "-o", d, str(svg)],
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            made = Path(d) / (svg.name + ".png")
            if r.returncode == 0 and made.exists():
                shutil.move(str(made), png)
                return True
            return False
    return subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE).returncode == 0


# ---------------------------------------------------------------------------
# Main.
# ---------------------------------------------------------------------------


def demo_argv(binary: Path, lang: str, tour: bool, demo_dir: Path) -> list:
    # --dir builds the demo vault at a fixed, neutral path, so the Storage screen
    # shows /tmp/chatvault-demo rather than a random per-user temp folder.
    argv = [str(binary), "demo", "--lang", lang, "--dir", str(demo_dir)]
    if not tour:
        argv.append("--no-tour")
    return argv


class DemoDir:
    """A fresh demo folder for one session, removed afterwards (it only ever holds made-up data)."""

    def __init__(self, path: Path):
        self.path = path

    def __enter__(self) -> Path:
        if self.path.exists():
            raise SystemExit(f"{self.path} already exists: remove it or pass --demo-dir <new folder>")
        return self.path

    def __exit__(self, *exc):
        if self.path.exists():
            shutil.rmtree(self.path, ignore_errors=True)
        return False


def capture(binary: Path, lang: str, theme: str, args) -> dict:
    """Runs one demo session and returns {scene name: (grid, title)}."""
    with DemoDir(args.demo_dir) as d:
        return _capture(binary, lang, theme, args, d)


def _capture(binary: Path, lang: str, theme: str, args, demo_dir: Path) -> dict:
    s = Session(demo_argv(binary, lang, False, demo_dir), args.cols, args.rows, theme, {})
    shots = {}
    try:
        if not s.pump(quiet=1.0, timeout=args.timeout):
            print(f"  warning: start-up did not settle within {args.timeout}s", file=sys.stderr)
        if not s.alive:
            raise RuntimeError("chatvault demo exited at start-up:\n" + s.log.decode("utf-8", "replace")[-2000:])
        for sc in scenes_for(lang):
            if args.scenes and sc.name not in args.scenes:
                continue
            for step in sc.steps:
                s.send(step)
            s.pump(quiet=args.settle, timeout=args.timeout)
            title = f"chatvault demo — {sc.note}" if lang == "en" else f"chatvault demo --lang zh — {sc.note}"
            shots[sc.name] = (s.screen.snapshot(), title, s.screen.text())
            for step in SCENE_RESET.get(sc.name, []):
                s.send(step)
            s.pump(quiet=0.3, timeout=args.timeout)
    finally:
        s.close()
    return shots


def capture_tour(binary: Path, lang: str, theme: str, args) -> list:
    """Runs the demo with its guided tour and returns one grid per tour stop."""
    with DemoDir(args.demo_dir) as d:
        return _capture_tour(binary, lang, theme, args, d)


def _capture_tour(binary: Path, lang: str, theme: str, args, demo_dir: Path) -> list:
    s = Session(demo_argv(binary, lang, True, demo_dir), args.cols, args.rows, theme, {})
    frames = []
    try:
        s.pump(quiet=1.0, timeout=args.timeout)
        prev = None
        for _ in range(10):
            s.pump(quiet=args.settle, timeout=args.timeout)
            text = s.screen.text()
            if text == prev:
                break
            frames.append(s.screen.snapshot())
            prev = text
            s.send(".")
    finally:
        s.close()
    return frames


def out_dir(base: Path, lang: str) -> Path:
    return base if lang == "zh" else base / lang


def check(args) -> int:
    ok = True

    def line(good: bool, what: str, hint: str = ""):
        nonlocal ok
        ok &= good
        print(f"  [{'ok' if good else 'FAIL'}] {what}" + (f"\n         {hint}" if hint and not good else ""))

    print("capture-screenshots --check (writes nothing)")
    line(sys.version_info >= (3, 9), f"Python {sys.version.split()[0]} (3.9+)")
    line(os.name == "posix", "POSIX pseudo-terminals (macOS / Linux)", "run it on macOS or Linux")
    binary = args.binary
    exe = binary.is_file() and os.access(binary, os.X_OK)
    line(exe, f"binary {binary}", "build it first: make build   (or pass --binary <path>)")
    if exe:
        r = subprocess.run([str(binary), "demo", "--help"], capture_output=True, text=True)
        line(r.returncode == 0 and "--no-tour" in r.stdout, "`chatvault demo --help` offers --no-tour",
             "this binary predates `chatvault demo`; rebuild from a current checkout")
    parent = args.out if args.out.exists() else args.out.parent
    line(os.access(parent, os.W_OK), f"output folder {args.out} is writable")
    line(not args.demo_dir.exists() and os.access(args.demo_dir.parent, os.W_OK),
         f"demo folder {args.demo_dir} is free and its parent writable",
         "remove it (it only ever holds the made-up demo vault) or pass --demo-dir <new folder>")
    conv = png_converter()
    print(f"  [{'ok' if conv else '--'}] PNG converter: {conv or 'none (SVG only; install librsvg or ImageMagick for PNG)'}")
    print(f"  [{'ok' if shutil.which('magick') else '--'}] GIF (--gif): {'magick' if shutil.which('magick') else 'needs ImageMagick'}")
    for lang in args.langs:
        names = ", ".join(sc.name for sc in scenes_for(lang))
        print(f"  scenes ({lang}): {names}  ->  {out_dir(args.out, lang)}")
    print("all good" if ok else "not ready: fix the FAIL lines above")
    return 0 if ok else 1


def main(argv=None) -> int:
    p = argparse.ArgumentParser(
        prog="capture-screenshots.py",
        description="Capture chatvault TUI screenshots (dark & light SVG, optional PNG/GIF) from the "
                    "synthetic `chatvault demo`. No real chat data is ever read.",
        epilog="Regenerate every README / docs visual: make build && python3 scripts/capture-screenshots.py\n"
               "Verify the environment without writing anything: python3 scripts/capture-screenshots.py --check",
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    p.add_argument("--binary", type=Path, default=REPO / "bin" / "chatvault", help="chatvault binary (default: ./bin/chatvault)")
    p.add_argument("--out", type=Path, default=REPO / "docs" / "assets", help="output folder (default: docs/assets; English goes to <out>/en)")
    p.add_argument("--lang", dest="langs", nargs="+", choices=["zh", "en"], default=["zh", "en"], help="UI languages (default: zh en)")
    p.add_argument("--theme", dest="themes", nargs="+", choices=list(THEMES), default=list(THEMES), help="themes (default: dark light)")
    p.add_argument("--scene", dest="scenes", nargs="+", help="only these scenes (default: all; see --check for names)")
    p.add_argument("--demo-dir", type=Path, default=Path("/tmp/chatvault-demo"),
                   help="where each session builds (and afterwards removes) the demo vault; must not exist "
                        "(default: /tmp/chatvault-demo)")
    p.add_argument("--cols", type=int, default=116, help="terminal columns (default: 116)")
    p.add_argument("--rows", type=int, default=30, help="terminal rows (default: 30)")
    p.add_argument("--settle", type=float, default=0.7, help="seconds of no output that count as a settled screen (default: 0.7)")
    p.add_argument("--timeout", type=float, default=10.0, help="max seconds to wait per step (default: 10)")
    p.add_argument("--png", choices=["auto", "yes", "no"], default="auto", help="also write PNG (auto: when a converter exists)")
    p.add_argument("--gif", action="store_true", help="also render the guided tour as demo-tour.gif per language, in the first --theme (needs ImageMagick)")
    p.add_argument("--text", action="store_true", help="also write a plain-text dump of each screen (for debugging)")
    p.add_argument("--check", action="store_true", help="check the environment and print the plan; write nothing")
    args = p.parse_args(argv)
    args.binary = args.binary if args.binary.is_absolute() else (Path.cwd() / args.binary)
    args.out = args.out if args.out.is_absolute() else (Path.cwd() / args.out)

    if args.check:
        return check(args)
    if os.name != "posix":
        print("needs a POSIX pseudo-terminal (macOS or Linux)", file=sys.stderr)
        return 2
    if not (args.binary.is_file() and os.access(args.binary, os.X_OK)):
        print(f"no chatvault binary at {args.binary}: run `make build` first (or pass --binary)", file=sys.stderr)
        return 2

    conv = None
    if args.png != "no":
        conv = png_converter()
        if conv is None and args.png == "yes":
            print("--png yes: no converter found (rsvg-convert, magick or qlmanage)", file=sys.stderr)
            return 2
    written = []
    for lang in args.langs:
        dest = out_dir(args.out, lang)
        dest.mkdir(parents=True, exist_ok=True)
        for theme in args.themes:
            print(f"capturing demo --lang {lang} ({theme}) ...", flush=True)
            shots = capture(args.binary, lang, theme, args)
            for name, (grid, title, text) in shots.items():
                svg = dest / f"tui-{name}-{theme}.svg"
                svg.write_text(render_svg(grid, theme, title), encoding="utf-8")
                written.append(svg)
                if args.text:
                    (dest / f"tui-{name}-{theme}.txt").write_text(text + "\n", encoding="utf-8")
                if conv:
                    png = svg.with_suffix(".png")
                    if to_png(svg, png, conv):
                        written.append(png)
                    else:
                        print(f"  warning: {conv} could not convert {svg.name}", file=sys.stderr)

    if args.gif:
        if not shutil.which("magick"):
            print("--gif needs ImageMagick (`magick`); skipped", file=sys.stderr)
        else:
            theme = args.themes[0]
            tool = png_converter()
            for lang in args.langs:
                print(f"capturing the guided tour (--lang {lang}, {theme}) ...", flush=True)
                frames = capture_tour(args.binary, lang, theme, args)
                dest = out_dir(args.out, lang)
                dest.mkdir(parents=True, exist_ok=True)
                with tempfile.TemporaryDirectory() as d:
                    pngs = []
                    for i, grid in enumerate(frames):
                        svg = Path(d) / f"f{i:02d}.svg"
                        svg.write_text(render_svg(grid, theme, "chatvault demo — guided tour (T)"), encoding="utf-8")
                        png = svg.with_suffix(".png")
                        if tool and to_png(svg, png, tool, scale=1):
                            pngs.append(str(png))
                    gif = dest / "demo-tour.gif"
                    if pngs:
                        subprocess.run(["magick", "-delay", "300", "-loop", "0", *pngs, "-layers", "Optimize", str(gif)], check=True)
                        written.append(gif)
                    else:
                        print(f"  warning: no PNG converter; {gif.name} for {lang} skipped", file=sys.stderr)

    print(f"\nwrote {len(written)} file(s):")
    for f in written:
        try:
            print("  " + str(f.relative_to(Path.cwd())))
        except ValueError:
            print("  " + str(f))
    print("\nregenerate everything: make build && python3 scripts/capture-screenshots.py"
          "\nreview the images before committing them; README.md uses docs/assets/, README.en.md docs/assets/en/.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
