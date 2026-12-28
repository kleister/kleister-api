#!/usr/bin/env python3
"""List the markdown lines over 80 characters with the reason they may be long.

Reasons: table, code, heading, definition, unbreakable (one token that cannot
be wrapped), inline-code (a code span that has spaces but must not be broken). Anything else is unexplained and fails the run. Inline links of
the form [text](https://...) outside code are reported as well.
"""
import re
import subprocess
import sys

LIMIT = 80
SKIP = ("CHANGELOG.md", ".claude/skills/")


def files():
    out = subprocess.check_output(["git", "ls-files", "*.md"], text=True)
    return [f for f in out.split() if not f.startswith(SKIP) and f not in SKIP]


def classify(line, in_code):
    if in_code or line.startswith("    "):
        return "code"
    if line.lstrip().startswith("|"):
        return "table"
    if line.startswith("#"):
        return "heading"
    if re.match(r"^\[[^\]]+\]: ", line):
        return "definition"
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
            if not in_code and re.search(r"\]\(https?://", re.sub(r"`[^`]*`", "", line)):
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
