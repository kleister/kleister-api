#!/usr/bin/env python3
"""Generates chart/values.schema.json from chart/values.yaml.

The structure and the defaults come from the values (read with yq), the types
and descriptions from the `# -- (type) description` comments in front of a key,
the format helm-docs reads. An object that has keys in the values is closed, so
that Helm refuses a key that no template reads (a typo); free-form objects (the
resources, the security contexts, annotations, labels) stay open. A value that
is `~` or empty in the values accepts null. Whole numbers with a lower bound
(MINIMUM, by path) get a `minimum`, keys with a fixed set of values (ENUMS, by
path) an `enum`.

Usage: schema.py [--check] [chart directory]   (default: chart)

With --check nothing is written: the exit code is 1 when values.schema.json is
not what the values generate, which is how a stale schema is found.
"""

import json
import re
import subprocess
import sys
from pathlib import Path

TYPES = {
    "string": "string",
    "int": "integer",
    "bool": "boolean",
    "float": "number",
    "list": "array",
    "object": "object",
}

# Objects that have keys in the values and still take others.
OPEN = {"resources", "securityContext", "podSecurityContext", "updateStrategy", "capabilities", "seccompProfile", "affinity", "nodeSelector"}

# Maps of free keys: the path and the schema of their values.
FREE_MAPS = {
    "config.database.options": {"type": "string"},
    "config.authz.options": {"type": "string"},
    "config.auth.dex.storage.options": {"type": "string"},
}

# Lists of strings that are empty in the values.
STRING_LISTS = {
    "pullSecrets",
    "hostnames",
    "accessModes",
    "trusted_proxies",
    "link_by",
    "subjects",
    "emails",
    "groups",
    "locales",
    "tags",
}

# Keys whose value may be a number as well, `--set` makes a number of 1.2.
LOOSE = {"tag", "port"}

# Lower bounds of whole numbers, by the pattern of their path.
MINIMUM = [
    (re.compile(r"^runner\.terminationGracePeriodSeconds$"), 20),
    (re.compile(r"^runner\.podDisruptionBudget\.maxUnavailable$"), 0),
    (re.compile(r"^server\.replicas$"), 1),
    (re.compile(r"^runner\.replicas$"), 0),
    (re.compile(r"^(server|runner)\.(service\.port|metrics\.port|metrics\.internalPort)$"), 1),
    (re.compile(r"^server\.podDisruptionBudget\.minAvailable$"), 0),
    (re.compile(r"^config\.runner\.concurrency$"), 1),
    (re.compile(r"^config\.state\.(inline_max|retain)$"), 0),
]

# Keys with a fixed set of values, by path. They are the values the code
# accepts (pkg/config, SPEC.md); an empty string stays allowed where the
# default is empty.
ENUMS = {
    "profile": ["standalone", "ha"],
    "updateStrategy.type": ["RollingUpdate", "Recreate"],
    "config.log.level": ["panic", "fatal", "error", "warn", "info", "debug", "trace"],
    "config.database.driver": ["sqlite3", "postgres", "postgresql", "mysql", "mariadb"],
    "config.auth.mode": ["embedded", "external"],
    "config.auth.provision": ["allow", "require-preprovisioned"],
    "config.authz.mode": ["embedded", "external"],
    "config.authz.driver": ["sqlite3", "postgres", "postgresql", "mysql", "mariadb"],
    "config.queue.driver": ["embedded", "nats", "redis"],
    "config.queue.embedded.store": ["file", "memory"],
    "config.upload.driver": ["file", "s3"],
    "config.ratelimit.driver": ["memory", "redis"],
    "config.ratelimit.fail": ["open", "closed"],
    "config.admin.password_policy": ["initial", "enforce"],
    "config.i18n.default": ["en", "de"],
    "config.sandbox.driver": ["host", "bubblewrap", "container", "kubernetes"],
    "config.sandbox.container.runtime": ["docker", "podman"],
    "server.service.type": ["ClusterIP", "NodePort", "LoadBalancer"],
    "runner.service.type": ["ClusterIP", "NodePort", "LoadBalancer"],
    "server.image.pullPolicy": ["Always", "IfNotPresent", "Never"],
    "runner.image.pullPolicy": ["Always", "IfNotPresent", "Never"],
    "migrate.image.pullPolicy": ["Always", "IfNotPresent", "Never"],
}

# Items of the lists that hold strings of a fixed set.
ENUM_ITEMS = {
    "config.auth.link_by": ["sub", "email", "username", "upn"],
    "config.i18n.locales": ["en", "de"],
}

def comments(text):
    """Maps the dotted path of every key to (type, description)."""
    found = {}
    stack = []  # (indent, key)
    block = []
    skip = None  # indent of a list whose items are skipped

    for raw in text.split("\n"):
        stripped = raw.strip()
        indent = len(raw) - len(raw.lstrip())

        if not stripped:
            block = []
            continue

        if stripped.startswith("#"):
            block.append(stripped.lstrip("#").strip())
            continue

        if skip is not None:
            if indent > skip:
                block = []
                continue
            skip = None

        if stripped.startswith("-"):
            skip = indent
            block = []
            continue

        match = re.match(r"^([A-Za-z0-9_\-]+):(\s|$)(.*)$", stripped)

        if not match:
            block = []
            continue

        while stack and stack[-1][0] >= indent:
            stack.pop()

        key = match.group(1)
        stack.append((indent, key))
        path = ".".join(k for _, k in stack)

        doc = None
        for number, line in enumerate(block):
            if line.startswith("-- "):
                doc = block[number:]
                break

        if doc:
            first = re.match(r"^-- (?:\((\w+)\) ?)?(.*)$", doc[0])
            kind = first.group(1)
            words = [first.group(2)] + [l for l in doc[1:] if not l.startswith("@default")]
            description = " ".join(w for w in words if w).strip()
            found[path] = (kind, description)

        block = []

    return found


def scalar(kind, value, key):
    types = []

    if kind and kind in TYPES:
        types.append(TYPES[kind])
    elif value is not None:
        types.append({bool: "boolean", int: "integer", float: "number", str: "string"}[type(value)])

    if "integer" in types and value is not None and isinstance(value, float):
        types = ["number"]

    if key in LOOSE and "string" in types and "number" not in types:
        types.append("number")

    # `--set` makes a string of 0.5, only whole numbers and booleans are typed.
    if "number" in types and "string" not in types:
        types.append("string")

    if value is None and types:
        types.append("null")

    return {"type": types[0] if len(types) == 1 else types} if types else {}


def build(node, path, docs):
    kind, description = docs.get(path, (None, None))
    key = path.split(".")[-1]
    out = {}

    if isinstance(node, dict):
        if path in FREE_MAPS:
            out = {"type": "object", "additionalProperties": FREE_MAPS[path]}
        elif not node:
            out = {"type": "object"}
        else:
            out = {
                "type": "object",
                "properties": {k: build(v, f"{path}.{k}" if path else k, docs) for k, v in node.items()},
            }

            if key not in OPEN:
                out["additionalProperties"] = False
    elif isinstance(node, list):
        out = {"type": "array"}

        if path in ENUM_ITEMS:
            out["items"] = {"type": "string", "enum": ENUM_ITEMS[path]}
        elif node and all(isinstance(i, str) for i in node) or key in STRING_LISTS:
            out["items"] = {"type": "string"}
    else:
        out = scalar(kind, node, key)

        if path in ENUMS:
            out["enum"] = ENUMS[path]

        for pattern, minimum in MINIMUM:
            if pattern.match(path):
                if "integer" not in (out.get("type") if isinstance(out.get("type"), list) else [out.get("type")]):
                    raise SystemExit(f"{path} has a lower bound and is no whole number: {out.get('type')}")

                out["minimum"] = minimum

    if description:
        out["description"] = description

    return out


def missing(node, path, docs, found):
    """Collects the keys that have no description."""
    if path and path not in docs:
        found.append(path)

    if isinstance(node, dict) and path.split(".")[-1] not in OPEN:
        for k, v in node.items():
            missing(v, f"{path}.{k}" if path else k, docs, found)


def main():
    args = [a for a in sys.argv[1:] if a != "--check"]
    check = "--check" in sys.argv[1:]
    chart = Path(args[0] if args else "chart")
    values = json.loads(subprocess.check_output(["yq", "-o=json", ".", str(chart / "values.yaml")]))
    docs = comments((chart / "values.yaml").read_text())

    found = []
    missing(values, "", docs, found)

    if found:
        raise SystemExit("keys without a `# -- (type) description` comment in values.yaml:\n  " + "\n  ".join(found))

    schema = build(values, "", docs)
    schema["$schema"] = "https://json-schema.org/draft-07/schema#"
    schema["title"] = f"Values of the {json.loads(subprocess.check_output(['yq', '-o=json', '.name', str(chart / 'Chart.yaml')]))} chart"

    ordered = {k: schema[k] for k in ("$schema", "title", "type", "additionalProperties", "properties") if k in schema}
    text = json.dumps(ordered, indent=2, ensure_ascii=False) + "\n"
    target = chart / "values.schema.json"

    if check:
        if not target.exists() or target.read_text() != text:
            raise SystemExit(f"{target} is stale, run `mise run schema:values`")

        return

    target.write_text(text)


if __name__ == "__main__":
    main()
