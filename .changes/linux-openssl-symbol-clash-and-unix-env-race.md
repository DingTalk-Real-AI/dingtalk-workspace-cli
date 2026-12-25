---
category: Fixed
---

- **Linux OpenSSL dynamic symbol clash and Unix environment race** — Hide static archive symbols (`-Wl,--exclude-libs,ALL`) on Linux CGO builds and use single-token Zig cross-compiler wrappers so release and local Linux binaries never export vendored OpenSSL symbols into `.dynsym` or crash with `SIGSEGV` under offline `libcurl`/OpenSSL 3.x fallback, add CI and release `.dynsym` and offline sandbox smoke gates, and initialize `SKILLTRACE_CONFIG` once before native library loading on Unix without runtime `unsetenv` races.
