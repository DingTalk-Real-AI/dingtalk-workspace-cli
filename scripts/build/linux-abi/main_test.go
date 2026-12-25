// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package main

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/runtimepayload"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageLinuxABIReleaseLibraries(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			path := filepath.Join("..", "..", "..", "third_party", "runtimepayload", runtimepayload.PayloadVersion, "linux", arch, "libx7k2m9p4q1w8.so")
			var stderr bytes.Buffer
			if code := run([]string{path}, &stderr); code != 0 {
				t.Fatalf("bundled library rejected: %d, %s", code, &stderr)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(data, []byte("GLIBC_2.17")) {
				t.Fatal("fixture must contain the baseline symbol version")
			}
			// Preserve ELF layout while renaming an exported dynamic symbol to a
			// forbidden OpenSSL symbol name of the same length.
			if !bytes.Contains(data, []byte("k9Xm2pQv\x00")) {
				t.Fatal("fixture must contain exported symbol k9Xm2pQv")
			}
			leaked := bytes.ReplaceAll(data, []byte("k9Xm2pQv\x00"), []byte("EVP_test\x00"))
			leakedPath := filepath.Join(t.TempDir(), "leaked-openssl.so")
			if err := os.WriteFile(leakedPath, leaked, 0o600); err != nil {
				t.Fatal(err)
			}
			stderr.Reset()
			if code := run([]string{leakedPath}, &stderr); code != 1 || !strings.Contains(stderr.String(), "forbidden OpenSSL symbol") || !strings.Contains(stderr.String(), "EVP_test") {
				t.Fatalf("leaked OpenSSL dynamic export not rejected: %d, %s", code, &stderr)
			}

			// Preserve the ELF layout and version table offsets while raising the
			// actual version requirement, as a newer linker/sysroot would do.
			data = bytes.ReplaceAll(data, []byte("GLIBC_2.17"), []byte("GLIBC_2.18"))
			incompatible := filepath.Join(t.TempDir(), "newer-glibc.so")
			if err := os.WriteFile(incompatible, data, 0o600); err != nil {
				t.Fatal(err)
			}
			stderr.Reset()
			if code := run([]string{path, incompatible}, &stderr); code != 1 || !strings.Contains(stderr.String(), "requires GLIBC_2.18") {
				t.Fatalf("newer glibc requirement not rejected: %d, %s", code, &stderr)
			}
			file, err := elf.NewFile(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			// Break the dynamic-symbol string-table reference while keeping a
			// readable ELF header. A malformed symbol table must fail closed.
			sectionOffset := file.ByteOrder.Uint64(data[40:48])
			for i, section := range file.Sections {
				if section.Name == ".dynsym" {
					file.ByteOrder.PutUint32(data[sectionOffset+uint64(i)*64+40:], ^uint32(0))
				}
			}
			if err := os.WriteFile(incompatible, data, 0o600); err != nil {
				t.Fatal(err)
			}
			stderr.Reset()
			if code := run([]string{incompatible}, &stderr); code != 1 || !strings.Contains(stderr.String(), "string table") {
				t.Fatalf("invalid symbol table not rejected: %d, %s", code, &stderr)
			}
			corruptFile, err := elf.Open(incompatible)
			if err != nil {
				t.Fatal(err)
			}
			defer corruptFile.Close()
			if err := verifyDynamicExports(corruptFile); err == nil {
				t.Fatal("verifyDynamicExports accepted malformed dynamic symbol table")
			}
		})
	}
}

func TestCrossPlatformCoverageLinuxABIDynamicExports(t *testing.T) {
	t.Run("ignores imports local hidden and internal symbols", func(t *testing.T) {
		allowed := []elf.Symbol{
			{Name: "EVP_DigestInit_ex", Section: elf.SHN_UNDEF, Info: elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC)},
			{Name: "OPENSSL_init_ssl", Section: 1, Info: elf.ST_INFO(elf.STB_LOCAL, elf.STT_FUNC)},
			{Name: "CRYPTO_malloc", Section: 1, Info: elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC), Other: byte(elf.STV_HIDDEN)},
			{Name: "SSL_CTX_new", Section: 1, Info: elf.ST_INFO(elf.STB_WEAK, elf.STT_FUNC), Other: byte(elf.STV_INTERNAL)},
			{Name: "dws_safe_export", Section: 1, Info: elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC)},
			{Name: "dws_weak_export", Section: 1, Info: elf.ST_INFO(elf.STB_WEAK, elf.STT_FUNC)},
		}
		if err := verifyNoForbiddenExports(allowed); err != nil {
			t.Fatalf("allowed symbols rejected: %v", err)
		}
	})

	t.Run("rejects every forbidden OpenSSL prefix and caps sample output", func(t *testing.T) {
		prefixes := []string{"OPENSSL_", "EVP_", "CRYPTO_", "BIO_", "X509_", "SSL_", "ERR_", "ASN1_", "BN_"}
		var all []elf.Symbol
		for _, prefix := range prefixes {
			sym := elf.Symbol{
				Name:    prefix + "test_symbol",
				Section: 1,
				Info:    elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC),
			}
			all = append(all, sym)
			if err := verifyNoForbiddenExports([]elf.Symbol{sym}); err == nil || !strings.Contains(err.Error(), sym.Name) {
				t.Fatalf("prefix %s not rejected: %v", prefix, err)
			}
		}
		err := verifyNoForbiddenExports(all)
		if err == nil || !strings.Contains(err.Error(), "exports 9 forbidden OpenSSL symbol(s)") {
			t.Fatalf("batch rejection = %v", err)
		}
		if strings.Contains(err.Error(), "BN_test_symbol") {
			t.Fatalf("sample output was not capped at 5 symbols: %v", err)
		}
	})

	t.Run("handles ELF without dynamic symbol table", func(t *testing.T) {
		var buf bytes.Buffer
		hdr := elf.Header64{
			Ident:     [elf.EI_NIDENT]byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)},
			Type:      uint16(elf.ET_EXEC),
			Machine:   uint16(elf.EM_X86_64),
			Version:   uint32(elf.EV_CURRENT),
			Ehsize:    64,
			Shentsize: 64,
		}
		if err := binary.Write(&buf, binary.LittleEndian, hdr); err != nil {
			t.Fatal(err)
		}
		file, err := elf.NewFile(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if err := verifyDynamicExports(file); err != nil {
			t.Fatalf("ELF without .dynsym rejected: %v", err)
		}
	})
}

func TestCrossPlatformCoverageLinuxABIVersions(t *testing.T) {
	for _, version := range []string{"GLIBC_2.2.5", "GLIBC_2.14", "GLIBC_2.17", "GLIBC_2.17.0"} {
		if !compatibleGLIBC(version) {
			t.Errorf("compatible version %s rejected", version)
		}
	}
	for _, version := range []string{"GLIBC_2.17.1", "GLIBC_2.18", "GLIBC_2.34", "GLIBC_3.0", "GLIBC_PRIVATE", "GLIBC_ABI_DT_RELR", "GLIBC_2.-1", "GLIBC_2.17.0.1"} {
		if compatibleGLIBC(version) {
			t.Errorf("incompatible or unknown version %s accepted", version)
		}
	}
}

func TestCrossPlatformCoverageLinuxABIMainAndInvalidFiles(t *testing.T) {
	testseam.Swap(t, &os.Args, []string{"linux-abi"})
	code := -1
	testseam.Swap(t, &exitProcess, func(value int) { code = value })
	main()
	if code != 2 {
		t.Fatalf("missing arguments exit = %d", code)
	}
	var stderr bytes.Buffer
	if code := run([]string{filepath.Join(t.TempDir(), "missing")}, &stderr); code != 1 {
		t.Fatalf("missing ELF exit = %d", code)
	}
}
