---
category: Fixed
---

- **Linux OpenSSL dynamic symbol clash and Unix environment race** — Keep static archive symbols (such as vendored OpenSSL inside `libsafechat.a`) out of Linux `.dynsym` across both local GNU ld builds (`-Wl,--exclude-libs,ALL`) and release Zig cross-builds (single-token compiler wrappers stripping `-rdynamic` / `-Wl,--export-dynamic` / `-Wl,-E`) so Linux binaries never crash with `SIGSEGV` under offline `libcurl`/OpenSSL 3.x fallback, add CI and release `.dynsym` and offline sandbox smoke gates, and initialize `SKILLTRACE_CONFIG` once before native library loading on Unix without runtime `unsetenv` races.
