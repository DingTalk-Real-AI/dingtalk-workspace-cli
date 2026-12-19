// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build windows

package telemetry

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"golang.org/x/sys/windows"
)

func TestCrossPlatformCoverageWindowsTelemetryProcessRead(t *testing.T) {
	self := os.Getpid()
	handle, err := windows.OpenProcess(telemetryProcessAccess, false, uint32(self))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	proc, err := readTelemetryProcess(handle, self)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !sameExecutable(proc.Path, exe) || len(proc.Args) == 0 || proc.Created.Year() < 2000 {
		t.Fatalf("self=%+v exe=%s", proc, exe)
	}
	if shouldReapTelemetryWorker(proc, exe, self, time.Now()) {
		t.Fatal("live test process classified as a stale worker")
	}
	procs, err := platformTelemetryProcesses()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, candidate := range procs {
		if candidate.PID == self {
			found = true
		}
	}
	if !found {
		t.Fatalf("scan missed self %d (%s)", self, filepath.Base(exe))
	}
	terminated := false
	testseam.Swap(t, &winTerminate, func(windows.Handle, uint32) error {
		terminated = true
		return errors.New("must not terminate")
	})
	if err := platformKillTelemetryProcess(self); err != nil {
		t.Fatal(err)
	}
	if terminated {
		t.Fatal("killed the current process")
	}
	line := `"C:\Program Files\DingTalk\dws.exe" --_dws-telemetry-worker=1`
	args, err := windows.DecomposeCommandLine(line)
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 2 || args[1] != workerArgument {
		t.Fatalf("args=%q", args)
	}
	extra, err := windows.DecomposeCommandLine(`dws.exe --_dws-telemetry-worker=1 extra`)
	if err != nil || len(extra) == 2 {
		t.Fatalf("extra=%q err=%v", extra, err)
	}
}

func TestCrossPlatformCoverageWindowsTelemetrySnapshot(t *testing.T) {
	const image = `C:\tool\dws.exe`
	stubClose := func(windows.Handle) error { return nil }
	t.Run("executable", func(t *testing.T) {
		testseam.Swap(t, &winExecutable, func() (string, error) { return "", errors.New("no exe") })
		if _, err := platformTelemetryProcesses(); err == nil {
			t.Fatal("accepted missing executable")
		}
	})
	t.Run("unnamed", func(t *testing.T) {
		testseam.Swap(t, &winExecutable, func() (string, error) { return "", nil })
		procs, err := platformTelemetryProcesses()
		if err != nil || procs != nil {
			t.Fatalf("procs=%v err=%v", procs, err)
		}
	})
	t.Run("snapshot", func(t *testing.T) {
		testseam.Swap(t, &winExecutable, func() (string, error) { return image, nil })
		testseam.Swap(t, &winCreateSnapshot, func(uint32, uint32) (windows.Handle, error) {
			return 0, errors.New("snapshot failed")
		})
		if _, err := platformTelemetryProcesses(); err == nil {
			t.Fatal("accepted snapshot failure")
		}
	})
	t.Run("first", func(t *testing.T) {
		testseam.Swap(t, &winExecutable, func() (string, error) { return image, nil })
		testseam.Swap(t, &winCreateSnapshot, func(uint32, uint32) (windows.Handle, error) { return 1, nil })
		testseam.Swap(t, &winClose, stubClose)
		testseam.Swap(t, &winProcess32First, func(windows.Handle, *windows.ProcessEntry32) error {
			return errors.New("first failed")
		})
		if _, err := platformTelemetryProcesses(); err == nil {
			t.Fatal("accepted empty snapshot")
		}
	})
	t.Run("select", func(t *testing.T) {
		testseam.Swap(t, &winExecutable, func() (string, error) { return image, nil })
		testseam.Swap(t, &winCreateSnapshot, func(uint32, uint32) (windows.Handle, error) { return 1, nil })
		closed := 0
		testseam.Swap(t, &winClose, func(windows.Handle) error { closed++; return nil })
		iter := &telemetryEntryIter{entries: []windows.ProcessEntry32{
			telemetryProcessEntry(1, "other.exe"),
			telemetryProcessEntry(2, "DWS.EXE"),
			telemetryProcessEntry(4, "dws.exe"),
		}}
		testseam.Swap(t, &winProcess32First, iter.first)
		testseam.Swap(t, &winProcess32Next, iter.next)
		testseam.Swap(t, &winOpenProcess, func(_ uint32, _ bool, pid uint32) (windows.Handle, error) {
			if pid == 2 {
				return 0, windows.ERROR_ACCESS_DENIED
			}
			return windows.Handle(pid), nil
		})
		testseam.Swap(t, &winQueryImage, func(_ windows.Handle, _ uint32, dst *uint16, size *uint32) error {
			return writeTestImage(dst, size, image)
		})
		testseam.Swap(t, &winQueryInfo, commandLineQuery(`C:\tool\dws.exe --_dws-telemetry-worker=1`, 0, 0, nil))
		testseam.Swap(t, &winProcessTimes, createdQuery(time.Now().Add(-time.Hour)))
		procs, err := platformTelemetryProcesses()
		if err != nil || len(procs) != 1 || procs[0].PID != 4 || closed < 2 {
			t.Fatalf("procs=%+v err=%v closed=%d", procs, err, closed)
		}
	})
	t.Run("next", func(t *testing.T) {
		testseam.Swap(t, &winExecutable, func() (string, error) { return image, nil })
		testseam.Swap(t, &winCreateSnapshot, func(uint32, uint32) (windows.Handle, error) { return 1, nil })
		testseam.Swap(t, &winClose, stubClose)
		iter := &telemetryEntryIter{
			entries: []windows.ProcessEntry32{telemetryProcessEntry(4, "dws.exe")},
			nextErr: errors.New("snapshot truncated"),
		}
		testseam.Swap(t, &winProcess32First, iter.first)
		testseam.Swap(t, &winProcess32Next, iter.next)
		testseam.Swap(t, &winOpenProcess, func(uint32, bool, uint32) (windows.Handle, error) {
			return 4, nil
		})
		testseam.Swap(t, &winQueryImage, func(windows.Handle, uint32, *uint16, *uint32) error {
			return windows.ERROR_ACCESS_DENIED
		})
		procs, err := platformTelemetryProcesses()
		if err == nil || len(procs) != 0 {
			t.Fatalf("procs=%+v err=%v", procs, err)
		}
	})
}

func TestCrossPlatformCoverageWindowsTelemetryKill(t *testing.T) {
	const image = `C:\tool\dws.exe`
	stubClose := func(windows.Handle) error { return nil }
	stubOpen := func(uint32, bool, uint32) (windows.Handle, error) { return 7, nil }
	for _, pid := range []int{0, -1} {
		if err := platformKillTelemetryProcess(pid); err == nil {
			t.Fatalf("pid %d", pid)
		}
	}
	t.Run("open", func(t *testing.T) {
		testseam.Swap(t, &winOpenProcess, func(uint32, bool, uint32) (windows.Handle, error) {
			return 0, windows.ERROR_INVALID_PARAMETER
		})
		if err := platformKillTelemetryProcess(42); err == nil {
			t.Fatal("accepted open failure")
		}
	})
	t.Run("executable", func(t *testing.T) {
		testseam.Swap(t, &winOpenProcess, stubOpen)
		testseam.Swap(t, &winClose, stubClose)
		testseam.Swap(t, &winExecutable, func() (string, error) { return "", errors.New("no exe") })
		if err := platformKillTelemetryProcess(42); err == nil {
			t.Fatal("accepted missing executable")
		}
	})
	t.Run("read", func(t *testing.T) {
		testseam.Swap(t, &winOpenProcess, stubOpen)
		testseam.Swap(t, &winClose, stubClose)
		testseam.Swap(t, &winExecutable, func() (string, error) { return image, nil })
		testseam.Swap(t, &winQueryImage, func(windows.Handle, uint32, *uint16, *uint32) error {
			return windows.ERROR_ACCESS_DENIED
		})
		if err := platformKillTelemetryProcess(42); err == nil {
			t.Fatal("accepted unreadable process")
		}
	})
	t.Run("keep", func(t *testing.T) {
		terminated := false
		installWorkerProcess(t, image, `C:\tool\dws.exe version`, time.Now().Add(-time.Hour))
		testseam.Swap(t, &winTerminate, func(windows.Handle, uint32) error {
			terminated = true
			return nil
		})
		if err := platformKillTelemetryProcess(42); err != nil || terminated {
			t.Fatalf("err=%v terminated=%v", err, terminated)
		}
	})
	t.Run("terminate", func(t *testing.T) {
		var got windows.Handle
		installWorkerProcess(t, image, `C:\tool\dws.exe --_dws-telemetry-worker=1`, time.Now().Add(-time.Hour))
		testseam.Swap(t, &winTerminate, func(handle windows.Handle, code uint32) error {
			got = handle
			if code != 1 {
				t.Fatalf("exit=%d", code)
			}
			return errors.New("terminate failed")
		})
		if err := platformKillTelemetryProcess(42); err == nil || got != 7 {
			t.Fatalf("err=%v handle=%d", err, got)
		}
	})
}

func TestCrossPlatformCoverageWindowsTelemetryQueryEdges(t *testing.T) {
	const image = `C:\tool\dws.exe`
	t.Run("image grow", func(t *testing.T) {
		calls := 0
		testseam.Swap(t, &winQueryImage, func(_ windows.Handle, _ uint32, dst *uint16, size *uint32) error {
			calls++
			if calls == 1 {
				return windows.ERROR_INSUFFICIENT_BUFFER
			}
			return writeTestImage(dst, size, image)
		})
		got, err := queryFullImage(1)
		if err != nil || got != image || calls != 2 {
			t.Fatalf("image=%q err=%v calls=%d", got, err, calls)
		}
	})
	t.Run("image overflow", func(t *testing.T) {
		testseam.Swap(t, &winQueryImage, func(_ windows.Handle, _ uint32, _ *uint16, size *uint32) error {
			*size = *size + 1
			return nil
		})
		if _, err := queryFullImage(1); err == nil {
			t.Fatal("accepted overflowing image name")
		}
	})
	t.Run("image cap", func(t *testing.T) {
		testseam.Swap(t, &winQueryImage, func(windows.Handle, uint32, *uint16, *uint32) error {
			return windows.ERROR_INSUFFICIENT_BUFFER
		})
		if _, err := queryFullImage(1); !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
			t.Fatal(err)
		}
	})
	t.Run("command grow", func(t *testing.T) {
		testseam.Swap(t, &winQueryInfo, commandLineQuery(`C:\tool\dws.exe --_dws-telemetry-worker=1`, 1, 10000, windows.STATUS_BUFFER_TOO_SMALL))
		got, err := queryCommandLine(1)
		if err != nil || got != `C:\tool\dws.exe --_dws-telemetry-worker=1` {
			t.Fatalf("command=%q err=%v", got, err)
		}
	})
	t.Run("command double", func(t *testing.T) {
		testseam.Swap(t, &winQueryInfo, commandLineQuery(`C:\tool\dws.exe`, 1, 0, windows.STATUS_BUFFER_OVERFLOW))
		got, err := queryCommandLine(1)
		if err != nil || got != `C:\tool\dws.exe` {
			t.Fatalf("command=%q err=%v", got, err)
		}
	})
	t.Run("command cap", func(t *testing.T) {
		testseam.Swap(t, &winQueryInfo, commandLineQuery("", 100, 0, windows.STATUS_INFO_LENGTH_MISMATCH))
		if _, err := queryCommandLine(1); err == nil {
			t.Fatal("command line query did not stop")
		}
	})
	t.Run("command denied", func(t *testing.T) {
		installQuerySeams(t, image)
		testseam.Swap(t, &winQueryInfo, func(windows.Handle, int32, unsafe.Pointer, uint32, *uint32) error {
			return windows.STATUS_ACCESS_DENIED
		})
		if _, err := readTelemetryProcess(1, 42); !errors.Is(err, windows.STATUS_ACCESS_DENIED) {
			t.Fatalf("command line query error = %v", err)
		}
	})
	t.Run("large size hint then grow to cap", func(t *testing.T) {
		var sizes []uint32
		testseam.Swap(t, &winQueryInfo, func(_ windows.Handle, _ int32, _ unsafe.Pointer, size uint32, needed *uint32) error {
			sizes = append(sizes, size)
			*needed = 96000
			return windows.STATUS_BUFFER_TOO_SMALL
		})
		if _, err := queryCommandLine(1); err == nil || !slices.Equal(sizes, []uint32{512, 96000, maxCommandLineBytes}) {
			t.Fatalf("sizes=%v err=%v", sizes, err)
		}
	})
	t.Run("empty image", func(t *testing.T) {
		installQuerySeams(t, image)
		testseam.Swap(t, &winQueryImage, func(_ windows.Handle, _ uint32, _ *uint16, size *uint32) error {
			*size = 0
			return nil
		})
		if _, err := readTelemetryProcess(1, 42); err == nil {
			t.Fatal("accepted empty image")
		}
	})
	t.Run("empty command", func(t *testing.T) {
		installQuerySeams(t, image)
		testseam.Swap(t, &winQueryInfo, commandLineQuery("", 0, 0, nil))
		proc, err := readTelemetryProcess(1, 42)
		if err != nil || len(proc.Args) != 0 {
			t.Fatalf("proc=%+v err=%v", proc, err)
		}
	})
	t.Run("decompose", func(t *testing.T) {
		installQuerySeams(t, image)
		testseam.Swap(t, &winDecompose, func(string) ([]string, error) { return nil, errors.New("bad command") })
		if _, err := readTelemetryProcess(1, 42); err == nil {
			t.Fatal("accepted command parse failure")
		}
	})
	t.Run("times", func(t *testing.T) {
		installQuerySeams(t, image)
		testseam.Swap(t, &winProcessTimes, func(windows.Handle, *windows.Filetime, *windows.Filetime, *windows.Filetime, *windows.Filetime) error {
			return errors.New("no times")
		})
		if _, err := readTelemetryProcess(1, 42); err == nil {
			t.Fatal("accepted missing times")
		}
	})
	if !commandLineBufferTooSmall(windows.STATUS_INFO_LENGTH_MISMATCH) ||
		!commandLineBufferTooSmall(windows.STATUS_BUFFER_TOO_SMALL) ||
		!commandLineBufferTooSmall(windows.STATUS_BUFFER_OVERFLOW) ||
		commandLineBufferTooSmall(windows.STATUS_ACCESS_DENIED) {
		t.Fatal("command line status classification changed")
	}
	if _, err := decodeCommandLine([]byte{1}); err == nil {
		t.Fatal("short command line accepted")
	}
	header := int(unsafe.Sizeof(windows.NTUnicodeString{}))
	zero := make([]byte, header)
	if text, err := decodeCommandLine(zero); err != nil || text != "" {
		t.Fatalf("empty=%q err=%v", text, err)
	}
	odd := make([]byte, header)
	(*windows.NTUnicodeString)(unsafe.Pointer(&odd[0])).Length = 1
	if _, err := decodeCommandLine(odd); err == nil {
		t.Fatal("odd command line accepted")
	}
	missing := make([]byte, header)
	(*windows.NTUnicodeString)(unsafe.Pointer(&missing[0])).Length = 2
	if _, err := decodeCommandLine(missing); err == nil {
		t.Fatal("nil command line buffer accepted")
	}
	outside := make([]byte, header+4)
	other := []uint16{1, 0}
	raw := (*windows.NTUnicodeString)(unsafe.Pointer(&outside[0]))
	raw.Length = 2
	raw.Buffer = &other[0]
	if _, err := decodeCommandLine(outside); err == nil {
		t.Fatal("external command line pointer accepted")
	}
}

type telemetryEntryIter struct {
	entries []windows.ProcessEntry32
	i       int
	nextErr error
}

func (it *telemetryEntryIter) first(_ windows.Handle, entry *windows.ProcessEntry32) error {
	if len(it.entries) == 0 {
		return errors.New("empty snapshot")
	}
	*entry = it.entries[0]
	it.i = 1
	return nil
}

func (it *telemetryEntryIter) next(_ windows.Handle, entry *windows.ProcessEntry32) error {
	if it.i >= len(it.entries) {
		if it.nextErr != nil {
			return it.nextErr
		}
		return windows.ERROR_NO_MORE_FILES
	}
	*entry = it.entries[it.i]
	it.i++
	return nil
}

func telemetryProcessEntry(pid uint32, name string) windows.ProcessEntry32 {
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	entry.ProcessID = pid
	encoded, err := windows.UTF16FromString(name)
	if err != nil {
		panic(err)
	}
	copy(entry.ExeFile[:], encoded)
	return entry
}

func writeTestImage(dst *uint16, size *uint32, name string) error {
	encoded, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	if size == nil || int(*size) < len(encoded) {
		return windows.ERROR_INSUFFICIENT_BUFFER
	}
	copy(unsafe.Slice(dst, len(encoded)), encoded)
	*size = uint32(len(encoded) - 1)
	return nil
}

func commandLineQuery(command string, fails int, needed uint32, fail error) func(windows.Handle, int32, unsafe.Pointer, uint32, *uint32) error {
	calls := 0
	return func(_ windows.Handle, class int32, info unsafe.Pointer, infoLen uint32, retLen *uint32) error {
		if class != windows.ProcessCommandLineInformation {
			return windows.STATUS_INVALID_INFO_CLASS
		}
		calls++
		if calls <= fails {
			if retLen != nil {
				*retLen = needed
			}
			if fail == nil {
				fail = windows.STATUS_INFO_LENGTH_MISMATCH
			}
			return fail
		}
		return writeTestCommandLine(info, int(infoLen), command)
	}
}

func writeTestCommandLine(dst unsafe.Pointer, dstLen int, command string) error {
	chars, err := windows.UTF16FromString(command)
	if err != nil {
		return err
	}
	header := int(unsafe.Sizeof(windows.NTUnicodeString{}))
	payload := 0
	if len(chars) > 0 {
		payload = (len(chars) - 1) * 2
	}
	if dst == nil || dstLen < header+payload {
		return windows.STATUS_INFO_LENGTH_MISMATCH
	}
	raw := (*windows.NTUnicodeString)(dst)
	raw.Length = uint16(payload)
	raw.MaximumLength = raw.Length
	if payload == 0 {
		raw.Buffer = nil
		return nil
	}
	raw.Buffer = (*uint16)(unsafe.Add(dst, header))
	copy(unsafe.Slice(raw.Buffer, len(chars)-1), chars[:len(chars)-1])
	return nil
}

func createdQuery(created time.Time) func(windows.Handle, *windows.Filetime, *windows.Filetime, *windows.Filetime, *windows.Filetime) error {
	return func(_ windows.Handle, creation, _, _, _ *windows.Filetime) error {
		*creation = windows.NsecToFiletime(created.UnixNano())
		return nil
	}
}

func installWorkerProcess(t *testing.T, image, command string, created time.Time) {
	t.Helper()
	installQuerySeams(t, image)
	testseam.Swap(t, &winQueryInfo, commandLineQuery(command, 0, 0, nil))
	testseam.Swap(t, &winProcessTimes, createdQuery(created))
}

func installQuerySeams(t *testing.T, image string) {
	t.Helper()
	testseam.Swap(t, &winOpenProcess, func(uint32, bool, uint32) (windows.Handle, error) { return 7, nil })
	testseam.Swap(t, &winClose, func(windows.Handle) error { return nil })
	testseam.Swap(t, &winExecutable, func() (string, error) { return image, nil })
	testseam.Swap(t, &winQueryImage, func(_ windows.Handle, _ uint32, dst *uint16, size *uint32) error {
		return writeTestImage(dst, size, image)
	})
	testseam.Swap(t, &winQueryInfo, commandLineQuery(image, 0, 0, nil))
	testseam.Swap(t, &winProcessTimes, createdQuery(time.Now()))
}

// A stalled process query must not hold up dispatch, even for --version.
func TestCrossPlatformCoverageWindowsReaperReturnsWhileQueryBlocked(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	exited := make(chan struct{})
	testseam.Swap(t, &telemetrySelfExecutable, func() (string, error) {
		close(entered)
		<-release
		defer close(exited)
		return "", windows.ERROR_ACCESS_DENIED
	})
	returned := make(chan struct{})
	go func() {
		StartStaleWorkerReaper()
		close(returned)
	}()
	<-entered
	defer func() { close(release); <-exited }()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("command startup waited for a blocked image query")
	}
}

// CREATE_SUSPENDED leaves the initial thread stopped before the Go runtime
// can start the worker timer or acquire a slot. Keep the original handles so
// that both termination and survival assertions refer to the created processes.
func TestCrossPlatformCoverageReapSuspendedWindowsWorker(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	otherInstall := filepath.Join(t.TempDir(), filepath.Base(exe))
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherInstall, data, 0700); err != nil {
		t.Fatal(err)
	}
	foreignExe := filepath.Join(t.TempDir(), "unrelated.exe")
	if err := os.WriteFile(foreignExe, data, 0700); err != nil {
		t.Fatal(err)
	}
	worker := createSuspendedProcess(t, exe, workerArgument)
	foreign := createSuspendedProcess(t, foreignExe, workerArgument)
	other := createSuspendedProcess(t, otherInstall, workerArgument)
	public := createSuspendedProcess(t, exe, "version")
	assertState := func(label string, proc windows.ProcessInformation, timeout, want uint32) {
		t.Helper()
		got, err := windows.WaitForSingleObject(proc.Process, timeout)
		if err != nil || got != want {
			t.Fatalf("%s (pid %d): wait=%d want=%d err=%v", label, proc.ProcessId, got, want, err)
		}
	}
	reapWorkersSafely()
	assertState("young worker", worker, 0, uint32(windows.WAIT_TIMEOUT))
	time.Sleep(workerLifetime + 100*time.Millisecond)
	reapWorkersSafely()
	assertState("expired worker", worker, 3000, windows.WAIT_OBJECT_0)
	assertState("unrelated executable", foreign, 0, uint32(windows.WAIT_TIMEOUT))
	assertState("other installation", other, 0, uint32(windows.WAIT_TIMEOUT))
	assertState("normal command", public, 0, uint32(windows.WAIT_TIMEOUT))
}

func createSuspendedProcess(t *testing.T, exe string, arg string) windows.ProcessInformation {
	t.Helper()
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		t.Fatal(err)
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{exe, arg}))
	if err != nil {
		t.Fatal(err)
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(app, line, nil, nil, false, windows.CREATE_SUSPENDED, nil, nil, &si, &pi); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		windows.CloseHandle(pi.Thread)
		defer windows.CloseHandle(pi.Process)
		windows.TerminateProcess(pi.Process, 1)
		if state, err := windows.WaitForSingleObject(pi.Process, 5000); err != nil || state != windows.WAIT_OBJECT_0 {
			t.Errorf("cleanup pid %d: state=%d err=%v", pi.ProcessId, state, err)
		}
	})
	return pi
}
