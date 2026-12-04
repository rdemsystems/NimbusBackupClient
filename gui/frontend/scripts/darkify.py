"""Gives every fixed colour of the app's screens a CSS variable, with the
colour itself as the fallback (so the light themes look as before), and
writes the Dark theme's value of each variable to src/theme-dark.css.

Usage, from the repository root:
    python3 -I gui/frontend/scripts/darkify.py gui/frontend/src            report only
    python3 -I gui/frontend/scripts/darkify.py gui/frontend/src --write    change the files
    add --diff to list each style line it would change.

Run it again after adding a colour to a screen: what an earlier run did is
left as it is, and theme-dark.css is written anew. Each colour gets a role
from the property it is used in (fg text, bg background, bd border or
outline, sh shadow): the same grey can be text in one place and a background
in another, and its dark value depends on that. A colour in index.css
between the "darkify: off" and "darkify: on" markers is set by hand for both
themes and left alone. Colours it cannot place (not in a style property, or
in a chain of conditions) are listed for a hand edit: wrap them the same
way, var(--<role>-<rrggbb>, <colour>), and run it again.
"""
import colorsys, pathlib, re, sys

sys.stdout.reconfigure(encoding="utf-8")
SRC = pathlib.Path(sys.argv[1])
WRITE = "--write" in sys.argv
DIFF = "--diff" in sys.argv

COLOUR = re.compile(r"#[0-9a-fA-F]{8}\b|#[0-9a-fA-F]{6}\b|#[0-9a-fA-F]{3}\b|rgba?\(\s*\d+\s*,\s*\d+\s*,\s*\d+\s*(?:,\s*[\d.]+\s*)?\)|\b(?:white|black)\b")
ROLE_OF = {
    "color": "fg", "caretcolor": "fg", "fill": "fg", "stroke": "fg", "accentcolor": "fg",
    "textdecorationcolor": "fg",
    "background": "bg", "backgroundcolor": "bg", "backgroundimage": "bg",
    "border": "bd", "bordercolor": "bd", "bordertop": "bd", "borderbottom": "bd", "borderleft": "bd",
    "borderright": "bd", "borderleftcolor": "bd", "bordertopcolor": "bd", "borderbottomcolor": "bd",
    "borderrightcolor": "bd", "outline": "bd", "outlinecolor": "bd", "columnrule": "bd",
    "boxshadow": "sh", "textshadow": "sh",
}


def norm_key(k):
    return k.replace("-", "").lower()


def parse(c):
    """-> (r, g, b, a) with r, g, b 0..255 and a 0..1"""
    c = c.strip().lower()
    if c == "white":
        return 255, 255, 255, 1.0
    if c == "black":
        return 0, 0, 0, 1.0
    if c.startswith("#"):
        h = c[1:]
        if len(h) == 3:
            h = "".join(x * 2 for x in h)
        a = 1.0
        if len(h) == 8:
            a = int(h[6:8], 16) / 255
            h = h[:6]
        return int(h[0:2], 16), int(h[2:4], 16), int(h[4:6], 16), a
    nums = [x.strip() for x in c[c.index("(") + 1:-1].split(",")]
    a = float(nums[3]) if len(nums) > 3 else 1.0
    return int(nums[0]), int(nums[1]), int(nums[2]), a


def var_name(role, c):
    r, g, b, a = parse(c)
    name = f"{r:02x}{g:02x}{b:02x}"
    if a < 1:
        name += "-a" + str(round(a * 100))
    return f"--{role}-{name}"


def css(r, g, b, a):
    r, g, b = (max(0, min(255, round(v))) for v in (r, g, b))
    if a < 1:
        return f"rgba({r}, {g}, {b}, {a:g})"
    return f"#{r:02x}{g:02x}{b:02x}"


def dark(role, c):
    """The Dark theme's value of a colour used as role."""
    r, g, b, a = parse(c)
    h, l, s = colorsys.rgb_to_hls(r / 255, g / 255, b / 255)
    if a < 1:
        # Veils and halos: a white one lightens the light page; on the dark
        # page the same job is done by a dark one. Black shadows stay.
        if l > 0.9 and role in ("bg", "sh", "bd"):
            return css(18, 20, 24, a)
        return css(r, g, b, a)
    if role == "fg":
        if l >= 0.9:
            return css(r, g, b, a)          # white text sits on colour: kept
        if l <= 0.6:
            nl = max(1 - l * 0.85, 0.68)    # dark text: light, same hue
            ns = min(s, 0.75)
        else:
            nl, ns = max(l, 0.62), s        # light grey text (disabled): as it is
        rr, gg, bb = colorsys.hls_to_rgb(h, nl, ns)
        return css(rr * 255, gg * 255, bb * 255, a)
    if role == "bg":
        if l >= 0.78:
            # Page, cards and pale tints: dark, keeping a little of the tint.
            nl = 0.09 + (1 - l) * 0.55
            ns = min(s, 0.35)
            rr, gg, bb = colorsys.hls_to_rgb(h, nl, ns)
            return css(rr * 255, gg * 255, bb * 255, a)
        return css(r, g, b, a)              # accents, badges, dark bars: kept
    if role == "bd":
        if l >= 0.7:
            nl = 0.22 + (1 - l) * 0.5
            ns = min(s, 0.35)
            rr, gg, bb = colorsys.hls_to_rgb(h, nl, ns)
            return css(rr * 255, gg * 255, bb * 255, a)
        return css(r, g, b, a)
    return css(r, g, b, a)                  # shadows


used = {}       # variable -> (role, colour)
leftovers = []  # (file, line, text)

DONE = re.compile(r"var\(--(fg|bg|bd|sh)-[0-9a-f]{6}(?:-a\d+)?, ([^()]*(?:\([^()]*\))?)\)")


def note_done(text):
    """Colours an earlier run (or a hand edit) already made variables: kept in theme-dark.css."""
    for m in DONE.finditer(text):
        role, c = m.group(1), m.group(2).strip()
        used.setdefault(var_name(role, c), (role, c))


def wrap_value(role, value):
    def rep(m):
        c = m.group(0)
        name = var_name(role, c)
        used.setdefault(name, (role, c))
        return f"var({name}, {c})"
    # A var(...) already there is left alone, so the script can run again.
    parts = re.split(r"(var\((?:[^()]|\([^()]*\))*\))", value)
    return "".join(p if p.startswith("var(") else COLOUR.sub(rep, p) for p in parts)


# ---- JSX: string literals that are the value of a style key, or a branch
# of a condition that is (`key: cond ? 'x' : 'y'`).
JS_STR = re.compile(r"'(?:[^'\\\n]|\\.)*'|\"(?:[^\"\\\n]|\\.)*\"|`(?:[^`\\]|\\.)*?`")


def style_role(before):
    m = re.search(r"([A-Za-z]+)\s*:\s*[^:,{}]*$", before)
    if not m:
        m = re.search(r"([A-Za-z]+)\s*:\s*[^,{}]*\?[^,{}]*:\s*$", before)
    return ROLE_OF.get(norm_key(m.group(1))) if m else None


def own_documents(text):
    """Spans not to touch: a whole page written as text (the paper key's print page)."""
    return [(m.start(), m.end()) for m in re.finditer(r"`<!doctype html>.*?</html>`", text, re.S)]


def do_jsx(path):
    text = path.read_text(encoding="utf-8")
    note_done(text)
    spans = own_documents(text)
    out, pos, changed = [], 0, 0
    for m in JS_STR.finditer(text):
        lit = m.group(0)
        if not COLOUR.search(lit) or any(a <= m.start() < b for a, b in spans):
            continue
        line_start = text.rfind("\n", 0, m.start()) + 1
        before = text[line_start:m.start()]
        if before.lstrip().startswith(("//", "*")) or lit[1:].startswith("var("):
            continue
        role = style_role(before)
        if role is None:
            leftovers.append((path.name, text.count("\n", 0, m.start()) + 1, before.strip()[-50:] + lit[:70]))
            continue
        new = lit[0] + wrap_value(role, lit[1:-1]) + lit[-1]
        if new != lit:
            if DIFF:
                print(f"  {path.name}: {lit[:80]}")
            out.append(text[pos:m.start()])
            out.append(new)
            pos = m.end()
            changed += 1
    out.append(text[pos:])
    if WRITE and changed:
        path.write_text("".join(out), encoding="utf-8", newline="")
    return changed


# ---- CSS: declarations `property: value`, not custom properties.
DECL = re.compile(r"(?<![-\w])([a-z-]+)\s*:\s*([^;{}]+)")


def do_css(path):
    text = path.read_text(encoding="utf-8")
    note_done(text)
    changed, res = 0, []
    in_comment = hand = False
    for line in text.splitlines(keepends=True):
        if "darkify: off" in line:
            hand = True
        if "darkify: on" in line:
            hand = False
        if hand:
            res.append(line)
            continue
        if "/*" in line and "*/" not in line:
            in_comment = True
            res.append(line)
            continue
        if in_comment:
            in_comment = "*/" not in line
            res.append(line)
            continue
        if line.lstrip().startswith(("/*", "@supports", "@media")):
            res.append(line)
            continue

        def rep(m):
            nonlocal changed
            prop, value = m.group(1), m.group(2)
            if prop.startswith("--") or "color-mix" in value:
                return m.group(0)
            role = ROLE_OF.get(norm_key(prop))
            if role is None:
                if COLOUR.search(value):
                    leftovers.append((path.name, 0, m.group(0)[:90]))
                return m.group(0)
            new = wrap_value(role, value)
            if new == value:
                return m.group(0)
            changed += 1
            if DIFF:
                print("  css:", m.group(0).strip()[:100])
            return f"{prop}: {new}"
        res.append(DECL.sub(rep, line))
    if WRITE and changed:
        path.write_text("".join(res), encoding="utf-8", newline="")
    return changed


total = 0
for f in sorted(SRC.rglob("*.jsx")):
    if "node_modules" in f.parts:
        continue
    n = do_jsx(f)
    total += n
    if n:
        print(f"{f.name}: {n} literals")
n = do_css(SRC / "index.css")
print(f"index.css: {n} declarations")
total += n
print(f"total {total}, {len(used)} variables")

lines = ["/* Generated by gui/frontend/scripts/darkify.py from the colours of the",
         "   app's screens: the Dark theme's value of each (the light one is the",
         "   fallback written beside each var()). Do not edit by hand: run the",
         "   script again after adding a colour. Screen only: printing stays light. */",
         "@media screen {",
         ":root.theme-dark {",
         "    color-scheme: dark;"]
for name in sorted(used):
    role, c = used[name]
    lines.append(f"    {name}: {dark(role, c)};")
lines += ["}", "}", ""]
if WRITE:
    (SRC / "theme-dark.css").write_text("\n".join(lines), encoding="utf-8", newline="\n")
print("not placed:", len(leftovers))
for f, ln, t in leftovers:
    print(f"  {f}:{ln}: {t}")
