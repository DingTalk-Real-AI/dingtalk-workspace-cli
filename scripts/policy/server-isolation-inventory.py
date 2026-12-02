"""Freeze source occurrences, not just total counts, of process coupling.

This lexical inventory is a regression tripwire, not proof of runtime isolation.
Comments and strings are excluded; aliases and indirect calls require review.
Never refresh the baseline automatically in CI.
"""
import collections
import json
from pathlib import Path
import re
import sys

root = Path(sys.argv[1])
baseline = root / "scripts/policy/server-isolation-baseline.json"
tokens = re.compile(r'//[^\n]*|/\*[\s\S]*?\*/|"(?:\\.|[^"\\])*"|`[^`]*`|\'(?:\\.|[^\'\\])*\'')
coupling = re.compile(
    r"\b(?:os\s*\.\s*(?:Args|Getenv|LookupEnv|Environ|Stdout|Stderr|Stdin|Exit|Getwd|Chdir|Setenv|Unsetenv|Clearenv|Open|OpenFile|ReadFile|WriteFile|Create|Mkdir|MkdirAll|Remove|RemoveAll|Rename)"
    r"|fmt\s*\.\s*(?:Print|Printf|Println)|filepath\s*\.\s*Abs|deps\s*\.\s*(?:Out|Caller))\b"
)
inventory = collections.Counter()
paths = list(root.glob("*.go"))
for directory in ("cmd", "internal", "pkg"):
    paths.extend((root / directory).rglob("*.go"))
for path in sorted(paths):
    if path.name.endswith("_test.go"):
        continue
    source = tokens.sub(lambda m: " " * len(m[0]), path.read_text())
    for match in coupling.finditer(source):
        name = re.sub(r"\s+", "", match[0])
        inventory[f"{path.relative_to(root)}:{name}"] += 1
current = dict(sorted(inventory.items()))
if sys.argv[2:] == ["--write-baseline"]:
    baseline.write_text(json.dumps(current, indent=2) + "\n")
    print(f"wrote {sum(current.values())} reviewed source occurrences")
elif sys.argv[2:]:
    sys.exit("usage: check-server-isolation.sh [--write-baseline]")
else:
    expected = json.loads(baseline.read_text())
    additions = {key: count - expected.get(key, 0) for key, count in current.items()
                 if count > expected.get(key, 0)}
    if additions:
        print("New process coupling; route through request context or review explicitly:", file=sys.stderr)
        print(json.dumps(additions, indent=2), file=sys.stderr)
        sys.exit(1)
    print(f"server isolation inventory: {sum(current.values())} occurrences; no additions")
