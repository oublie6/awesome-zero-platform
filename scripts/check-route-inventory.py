#!/usr/bin/env python3
"""Fail CI on fixed route inventory drift; runtime-configured paths are excluded."""
from collections import Counter
from pathlib import Path
import re
import sys

root = Path(__file__).resolve().parent.parent / "server/apps/app-api"
inventory = (root / "contracts/routes.api").read_text(encoding="utf-8")
declared = Counter(
    (method.upper(), route)
    for method, route in re.findall(
        r"^\s*(get|post|put|patch|delete|head|options)\s+(/\S+)", inventory, re.M
    )
)
actual = Counter()
for directory in ("internal/securityhttp", "internal/adminhttp", "internal/handler"):
    for path in sorted((root / directory).rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        source = path.read_text(encoding="utf-8")
        for method, route in re.findall(
            r'Method:\s*http\.Method(\w+),\s*Path:\s*"([^"]+)"', source
        ):
            actual[(method.upper(), route)] += 1
if not actual or actual != declared or any(count != 1 for count in actual.values()):
    print("Undeclared routes:", actual - declared, file=sys.stderr)
    print("Unregistered routes:", declared - actual, file=sys.stderr)
    print("Duplicate registrations:", [key for key, count in actual.items() if count != 1], file=sys.stderr)
    sys.exit(1)
print(f"Verified {len(actual)} fixed route registrations.")
