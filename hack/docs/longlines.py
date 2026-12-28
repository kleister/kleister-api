#!/usr/bin/env python3
"""List the markdown lines over 80 characters with the reason they may be long.

Reasons: table, code, heading, definition, badge, unbreakable (one token that cannot
be wrapped), inline-code (a code span that has spaces but must not be broken).
Anything else is unexplained and fails the run. Inline links of the form
[text](https://...) outside code are reported as well, except where a reference
would only hide the target: badges, links to localhost and mail addresses.
"""
import re
import subprocess
import sys

LIMIT = 80
SKIP = ("CHANGELOG.md", ".claude/skills/", "chart/README.md")


def files():
    out = subprocess.check_output(["git", "ls-files", "*.md"], text=True)
    return [f for f in out.split() if not f.startswith(SKIP) and f not in SKIP]


def inline_link(line):
    """Reports an inline link that should be a reference."""
    line = re.sub(r"`[^`]*`", "", line)
    if line.startswith("[!["):
        return False
    line = re.sub(r"\]\(https?://(localhost|127\.0\.0\.1)[^)]*\)", "", line)
    return re.search(r"\]\(https?://", line) is not None


def classify(line, in_code):
    if in_code or line.startswith("    "):
        return "code"
    if line.lstrip().startswith("|"):
        return "table"
    if line.startswith("#"):
        return "heading"
    if re.match(r"^\[[^\]]+\]: ", line):
        return "definition"
    if line.startswith("[!["):
        return "badge"
    if len(re.sub(r"`[^`]*`", "`x`", line)) <= LIMIT:
        return "inline-code"
    words = re.sub(r"^\s*([-*+]|\d+\.)\s+", "", line).split(" ")
    if len([w for w in words if w]) <= 1:
        return "unbreakable"
    return None


def main():
    bad = 0
    counts = {}
    for path in files():
        in_code = False
        in_front = False
        for number, line in enumerate(open(path, encoding="utf-8").read().split("\n"), 1):
            if number == 1 and line == "---":
                in_front = True
                continue
            if in_front:
                in_front = line != "---"
                continue
            if line.lstrip().startswith("```"):
                in_code = not in_code
                continue
            if not in_code and inline_link(line):
                print(f"{path}:{number}: inline link, use a reference")
                bad += 1
            if not in_code and re.match(r"\s*>\s*\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\S*.", line):
                print(f"{path}:{number}: alert marker must be alone on its line")
                bad += 1
            if len(line) <= LIMIT:
                continue
            reason = classify(line, in_code)
            if reason is None:
                print(f"{path}:{number}: {len(line)} characters, unexplained")
                bad += 1
            else:
                counts[reason] = counts.get(reason, 0) + 1
    print("explained long lines:", counts or "none")
    return 1 if bad else 0


sys.exit(main())
