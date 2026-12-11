#!/usr/bin/env python3
"""What a screen reader meets in the Linux app.

Walks the AT-SPI tree of a running PangeaVPN (GTK_A11Y=atspi, on a session
bus with the accessibility bus up) and prints every interactive widget with
its role, name, description and states, the unnamed ones first.

  linux-atspi-survey.py [--app pangeavpn] [--wait 20] [--label settings]
                         [--strict] [--min-interactive N]

Exit status: 0 when the app was found (unnamed widgets are listed and
counted, and reported as GitHub warnings), 2 when no such app is on the
accessibility bus, which means the shell's accessibility never started.
With --strict an unnamed interactive widget is an error and the status 1;
so is a text or an image that is showing and says nothing, and a tree with
fewer interactive widgets than --min-interactive, where nothing was read
and so nothing was unnamed either. --tree prints the whole tree first.

--center-of REGEX prints only "X Y", the middle of the first showing
accessible whose whole name matches, in its window's coordinates, for a
pointer to be sent there (status 3 when there is none).
"""
import argparse
import re
import sys
import time

import pyatspi

INTERACTIVE = {
    "button", "push button", "toggle button", "check box", "radio button", "switch",
    "entry", "text", "password text", "combo box", "link", "menu item",
    "check menu item", "radio menu item", "list item", "page tab", "slider",
    "spin button",
}
# Roles that are there to say something: one that is showing with no name
# is an empty line of text, or a drawing nobody named, that a screen
# reader's cursor still stops on.
SPEAKING = {"label", "static", "image", "icon", "heading", "paragraph"}
STATES = {
    pyatspi.STATE_CHECKED: "checked",
    pyatspi.STATE_PRESSED: "pressed",
    pyatspi.STATE_EXPANDED: "expanded",
    pyatspi.STATE_SELECTED: "selected",
    pyatspi.STATE_BUSY: "busy",
    pyatspi.STATE_INVALID_ENTRY: "invalid",
    pyatspi.STATE_MODAL: "modal",
}


def find_app(name):
    desktop = pyatspi.Registry.getDesktop(0)
    seen = []
    for i in range(desktop.childCount):
        try:
            app = desktop.getChildAtIndex(i)
        except Exception:  # an app that left while we looked
            continue
        if app is None:
            continue
        seen.append(app.name or "")
        if (app.name or "").lower() == name.lower():
            return app, seen
    return None, seen


def center_of(acc, pattern, depth=0):
    """The middle of the first showing accessible named as pattern, or None."""
    if depth > 60:
        return None
    try:
        name = acc.name or ""
        showing = acc.getState().contains(pyatspi.STATE_SHOWING)
        count = acc.childCount
    except Exception:
        return None
    if showing and pattern.fullmatch(name):
        try:
            box = acc.queryComponent().getExtents(pyatspi.WINDOW_COORDS)
            if box.width > 0 and box.height > 0:
                return box.x + box.width // 2, box.y + box.height // 2
        except Exception:
            pass
    for i in range(count):
        try:
            child = acc.getChildAtIndex(i)
        except Exception:
            continue
        if child is not None:
            found = center_of(child, pattern, depth + 1)
            if found:
                return found
    return None


def walk(acc, depth, out):
    try:
        role = acc.getRoleName()
        name = acc.name or ""
        description = acc.description or ""
        state = acc.getState()
        states = [label for key, label in STATES.items() if state.contains(key)]
        showing = state.contains(pyatspi.STATE_SHOWING)
        count = acc.childCount
    except Exception:
        return
    out.append((depth, role, name, description, states, showing))
    for i in range(count):
        try:
            child = acc.getChildAtIndex(i)
        except Exception:
            continue
        if child is not None:
            walk(child, depth + 1, out)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--app", default="pangeavpn")
    parser.add_argument("--wait", type=float, default=20)
    parser.add_argument("--label", default="")
    parser.add_argument("--tree", action="store_true", help="print the whole tree too")
    parser.add_argument("--strict", action="store_true",
                        help="fail on an unnamed interactive widget, and on a text or an image that says nothing")
    parser.add_argument("--min-interactive", type=int, default=0)
    parser.add_argument("--center-of", default="", metavar="REGEX")
    args = parser.parse_args()

    deadline = time.time() + args.wait
    app, seen = find_app(args.app)
    while app is None and time.time() < deadline:
        time.sleep(0.5)
        app, seen = find_app(args.app)
    title = args.label or args.app
    if app is None:
        print(f"== {title}: no application named {args.app!r} on the accessibility bus (there: {seen})")
        return 2

    if args.center_of:
        found = center_of(app, re.compile(args.center_of))
        if not found:
            return 3
        print(f"{found[0]} {found[1]}")
        return 0

    nodes = []
    walk(app, 0, nodes)
    if args.tree:
        for depth, role, name, description, states, showing in nodes:
            flags = (" [" + ",".join(states) + "]") if states else ""
            hidden = "" if showing else " (not showing)"
            print(f"{'  ' * depth}{role}: {name!r}{flags}{hidden}")

    interactive = [n for n in nodes if n[1] in INTERACTIVE and n[5]]
    unnamed = [n for n in interactive if len(n[2].strip()) <= 1]
    silent = [n for n in nodes if n[1] in SPEAKING and n[5] and not n[2].strip() and not n[3].strip()]
    roles = sorted({n[1] for n in nodes})
    print(f"== {title}: {len(nodes)} accessibles, {len(interactive)} interactive and showing, {len(unnamed)} unnamed, "
          f"{len(silent)} with nothing to say")
    print(f"   roles in the tree: {', '.join(roles)}")
    for depth, role, _, _, _, _ in silent:
        print(f"     SILENT  {role:<14} at depth {depth}")
    for _, role, name, description, states, _ in unnamed:
        print(f"     UNNAMED {role:<14} name={name!r} description={description!r}")
    for _, role, name, description, states, _ in interactive:
        if len(name.strip()) > 1:
            flags = (" [" + ",".join(states) + "]") if states else ""
            more = f"  ({description[:60]})" if description else ""
            print(f"     {role:<14} {name[:70]!r}{flags}{more}")
    status = 0
    if unnamed:
        level = "error" if args.strict else "warning"
        print(f"::{level}::linux accessibility ({title}): {len(unnamed)} interactive widget(s) without a name")
        if args.strict:
            status = 1
    if silent:
        level = "error" if args.strict else "warning"
        print(f"::{level}::linux accessibility ({title}): {len(silent)} text(s) or image(s) with nothing to say")
        if args.strict:
            status = 1
    if len(interactive) < args.min_interactive:
        print(f"::error::linux accessibility ({title}): {len(interactive)} interactive widget(s) in the tree, "
              f"fewer than {args.min_interactive}: it was not read")
        status = 1
    return status


if __name__ == "__main__":
    sys.exit(main())
