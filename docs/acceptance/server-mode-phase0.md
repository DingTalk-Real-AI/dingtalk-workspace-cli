# DWSH-7408 — Phase 0 baseline

Source baseline: `f621116eb9d4660f556bfeb6404f1a5f3130f973`.
Branch: `feat/server-mode`. Measured on 2026-12-02, darwin/arm64,
Apple M6, Go 1.26.7. No server implementation is present in this phase.

Task: https://costack.alibaba-inc.com/issues/DWSH-7408
Source: https://project.aone.alibaba-inc.com/v2/project/2182446/req/89774891

## Reproduction

```sh
go test ./internal/app -run '^$' \
  -bench 'Benchmark(NewRequestRootCommand|ExecuteDryRun)$' -benchtime=3x -count=3
./scripts/policy/check-server-isolation.sh
```

The first benchmark builds the complete declaration-only tree without runtime
extensions. The second constructs a fresh complete runtime tree without plugins
and executes `--dry-run todo task create --title server-baseline --executors
benchmark-user` with isolated HOME/configuration and telemetry disabled.
Construction is included in dry-run timings. These are short baseline samples,
not P50/P99 service measurements or steady-state throughput claims.

| Benchmark / sample | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| NewRequestRootCommand / 1 | 15709305 | 20327429 | 241970 |
| NewRequestRootCommand / 2 | 16283542 | 20316717 | 241931 |
| NewRequestRootCommand / 3 | 15784583 | 20307637 | 241930 |
| ExecuteDryRun / 1 | 16285861 | 20443570 | 243166 |
| ExecuteDryRun / 2 | 15463319 | 20471458 | 243161 |
| ExecuteDryRun / 3 | 16598569 | 20463909 | 243172 |

The declaration-tree baseline already exceeds 10 ms. Phase 3/4 must measure
and address construction cost before claiming the service latency thresholds.
Existing dry-run preview output escapes Cobra's injected writers; this baseline
preserves that behavior and exposes a Phase 1 output-isolation migration site.

## Isolation gate

The lexical inventory freezes 1,765 production-source occurrences under cmd,
internal, pkg and root Go files. It excludes test files, comments and literals,
and records counts per file and symbol. New files and increases fail. Reductions
are allowed; a reviewed baseline refresh is required to freeze each reduction.
This is not an AST/dataflow analysis or proof of tenant isolation: import aliases,
indirect access, races and filesystem TOCTOU require later runtime tests/review.

Positive gate: exit 0. Negative probe: a temporary production file containing
`os.Stdout` and `os.Getenv` produced exit 1 naming both symbols. The probe was
removed and the gate returned exit 0. The check is wired into `make policy`.

Phase 0 exit criteria are met. Phase 1–4, HTTP/UDS execution, SEC-01–07,
race isolation, connection reuse, soak and real-environment acceptance remain
unimplemented/unverified; no server-readiness or release approval is claimed.
