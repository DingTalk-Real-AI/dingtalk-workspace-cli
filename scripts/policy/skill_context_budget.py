"""Check whole-file byte limits independently of generated-section checks."""

from pathlib import Path

# Keep the existing four caps. Other roots start at their current byte size.
ROOT_MAX_BYTES = {
    "aicard": 17287,
    "aisearch": 9000,
    "aitable": 71358,
    "calendar": 15861,
    "chat": 9500,
    "contact": 13807,
    "doc": 12000,
    "drive": 16195,
    "event": 10000,
    "mail": 9480,
    "minutes": 18302,
    "misc": 26534,
    "shared": 7035,
    "tag": 8033,
    "todo": 12201,
    "wiki": 14130,
}
RUNTIME_CONTRACT = "dingtalk-shared/references/runtime-contract.md"
RUNTIME_MAX_BYTES = 3000


def check_budgets(multi):
    limits = {
        multi / f"dingtalk-{product}" / "SKILL.md": limit
        for product, limit in ROOT_MAX_BYTES.items()
    }
    for path in sorted(multi.glob("*/SKILL.md")):
        if path not in limits:
            raise ValueError(f"missing skill context budget: {path}")

    limits[multi / RUNTIME_CONTRACT] = RUNTIME_MAX_BYTES
    for path, limit in limits.items():
        size = path.stat().st_size
        if size > limit:
            raise ValueError(f"skill context budget exceeded: {path} is {size} bytes (max {limit})")
    return len(limits) - 1


if __name__ == "__main__":
    try:
        count = check_budgets(Path("skills/multi"))
    except (OSError, ValueError) as error:
        raise SystemExit(str(error))
    print(f"skill context budget: ok ({count} roots and runtime-contract.md)")
