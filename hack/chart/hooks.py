#!/usr/bin/env python3
"""Checks the pre-install hooks of a rendered chart.

A hook runs before the objects of the release exist, so it may only reference
objects that are hook resources of a lower weight themselves or that the user
provides (an object the chart does not render at all, like an existing Secret).
A reference to an object that is a regular part of the release fails the check.

Usage: helm template <release> chart -f values.yaml | hooks.py
"""

import json
import subprocess
import sys


def documents(text):
    out = subprocess.run(
        ["yq", "-o=json", "-I=0", "-N", "."], input=text, capture_output=True, text=True, check=True
    ).stdout

    return [json.loads(line) for line in out.splitlines() if line.strip() and line.strip() != "null"]


def hook(doc):
    annotations = (doc.get("metadata") or {}).get("annotations") or {}
    events = annotations.get("helm.sh/hook", "")

    if "pre-install" not in events and "pre-upgrade" not in events:
        return None

    return int(annotations.get("helm.sh/hook-weight", "0"))


def references(pod):
    refs = set()

    for container in pod.get("initContainers", []) + pod.get("containers", []):
        for env in container.get("env", []):
            source = env.get("valueFrom", {})

            if "secretKeyRef" in source:
                refs.add(("Secret", source["secretKeyRef"]["name"]))

            if "configMapKeyRef" in source:
                refs.add(("ConfigMap", source["configMapKeyRef"]["name"]))

        for source in container.get("envFrom", []):
            if "secretRef" in source:
                refs.add(("Secret", source["secretRef"]["name"]))

            if "configMapRef" in source:
                refs.add(("ConfigMap", source["configMapRef"]["name"]))

    for volume in pod.get("volumes", []):
        if "secret" in volume:
            refs.add(("Secret", volume["secret"]["secretName"]))

        if "configMap" in volume:
            refs.add(("ConfigMap", volume["configMap"]["name"]))

        if "persistentVolumeClaim" in volume:
            refs.add(("PersistentVolumeClaim", volume["persistentVolumeClaim"]["claimName"]))

    for pull in pod.get("imagePullSecrets", []):
        refs.add(("Secret", pull["name"]))

    if pod.get("serviceAccountName"):
        refs.add(("ServiceAccount", pod["serviceAccountName"]))

    return refs


def main():
    docs = documents(sys.stdin.read())
    objects = {}

    for doc in docs:
        objects[(doc["kind"], doc["metadata"]["name"])] = (doc, hook(doc))

    failed = False
    checked = 0

    for (kind, name), (doc, weight) in objects.items():
        if weight is None or kind not in ("Job", "Pod"):
            continue

        checked += 1
        pod = doc["spec"]["template"]["spec"] if kind == "Job" else doc["spec"]

        for ref in sorted(references(pod)):
            if ref not in objects:
                print(f"{kind}/{name}: {ref[0]}/{ref[1]} is not rendered by the chart, it must exist before the install")
                continue

            _, ref_weight = objects[ref]

            if ref_weight is None:
                print(f"FAIL {kind}/{name}: {ref[0]}/{ref[1]} is a regular object of the release, it does not exist yet", file=sys.stderr)
                failed = True
            elif ref_weight >= weight:
                print(f"FAIL {kind}/{name}: {ref[0]}/{ref[1]} is a hook of weight {ref_weight}, not below {weight}", file=sys.stderr)
                failed = True
            else:
                print(f"{kind}/{name}: {ref[0]}/{ref[1]} is a hook of weight {ref_weight}, created before")

    print(f"checked {checked} hook job(s)")

    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
