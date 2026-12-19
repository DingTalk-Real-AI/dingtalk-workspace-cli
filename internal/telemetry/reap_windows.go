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
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	telemetryProcessAccess = windows.PROCESS_QUERY_LIMITED_INFORMATION |
		windows.PROCESS_QUERY_INFORMATION |
		windows.PROCESS_TERMINATE
	maxCommandLineBytes = 1 << 17
	maxImageNameChars   = 32768
)

var (
	winExecutable     = platformSelfExecutable
	winCreateSnapshot = windows.CreateToolhelp32Snapshot
	winClose          = windows.CloseHandle
	winProcess32First = windows.Process32First
	winProcess32Next  = windows.Process32Next
	winOpenProcess    = windows.OpenProcess
	winQueryImage     = windows.QueryFullProcessImageName
	winQueryInfo      = windows.NtQueryInformationProcess
	winProcessTimes   = windows.GetProcessTimes
	winDecompose      = windows.DecomposeCommandLine
	winTerminate      = windows.TerminateProcess
)

// StartStaleWorkerReaper never waits for the snapshot or for process access.
// If a short command exits first, another invocation can retry.
func StartStaleWorkerReaper() {
	go reapWorkersSafely()
}

func platformSelfExecutable() (string, error) {
	return queryFullImage(windows.CurrentProcess())
}

func platformTelemetryProcesses() ([]telemetryOSProcess, error) {
	self, err := winExecutable()
	if err != nil {
		return nil, err
	}
	want := filepath.Base(self)
	if want == "" || want == "." || want == string(filepath.Separator) {
		return nil, nil
	}
	snap, err := winCreateSnapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = winClose(snap) }()
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := winProcess32First(snap, &entry); err != nil {
		return nil, err
	}
	var found []telemetryOSProcess
	for {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, want) {
			if proc, ok := inspectTelemetryProcess(entry.ProcessID); ok {
				found = append(found, proc)
			}
		}
		err = winProcess32Next(snap, &entry)
		if err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return found, nil
			}
			return found, err
		}
	}
}

func inspectTelemetryProcess(pid uint32) (telemetryOSProcess, bool) {
	handle, err := winOpenProcess(telemetryProcessAccess, false, pid)
	if err != nil {
		return telemetryOSProcess{}, false
	}
	defer func() { _ = winClose(handle) }()
	proc, err := readTelemetryProcess(handle, int(pid))
	if err != nil {
		return telemetryOSProcess{}, false
	}
	return proc, true
}

func platformKillTelemetryProcess(pid int) error {
	if pid <= 0 {
		return errors.New("invalid telemetry worker pid")
	}
	handle, err := winOpenProcess(telemetryProcessAccess, false, uint32(pid))
	if err != nil {
		return err
	}
	defer func() { _ = winClose(handle) }()
	self, err := winExecutable()
	if err != nil {
		return err
	}
	// Hold this handle across the identity check so the PID cannot be
	// reused by an unrelated process before TerminateProcess.
	proc, err := readTelemetryProcess(handle, pid)
	if err != nil {
		return err
	}
	if !shouldReapTelemetryWorker(proc, self, os.Getpid(), time.Now()) {
		return nil
	}
	return winTerminate(handle, 1)
}

func readTelemetryProcess(handle windows.Handle, pid int) (telemetryOSProcess, error) {
	path, err := queryFullImage(handle)
	if err != nil {
		return telemetryOSProcess{}, err
	}
	if path == "" {
		return telemetryOSProcess{}, errors.New("empty process image")
	}
	command, err := queryCommandLine(handle)
	if err != nil {
		return telemetryOSProcess{}, err
	}
	args, err := winDecompose(command)
	if err != nil {
		return telemetryOSProcess{}, err
	}
	created, err := queryCreated(handle)
	if err != nil {
		return telemetryOSProcess{}, err
	}
	return telemetryOSProcess{PID: pid, Path: path, Args: args, Created: created}, nil
}

func queryFullImage(handle windows.Handle) (string, error) {
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n := uint32(len(buf))
		err := winQueryImage(handle, 0, &buf[0], &n)
		if err == nil {
			if int(n) > len(buf) {
				return "", errors.New("process image name overflow")
			}
			return windows.UTF16ToString(buf[:n]), nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || len(buf) >= maxImageNameChars {
			return "", err
		}
		next := len(buf) * 2
		if next > maxImageNameChars {
			next = maxImageNameChars
		}
		buf = make([]uint16, next)
	}
}

func queryCommandLine(handle windows.Handle) (string, error) {
	// uint64 elements keep the UNICODE_STRING the kernel writes pointer-aligned.
	words := make([]uint64, 64)
	var pin runtime.Pinner
	defer pin.Unpin()
	for {
		// The kernel writes an interior pointer into this buffer. Pin it until
		// the UTF-16 bytes have been copied out.
		pin.Unpin()
		pin.Pin(&words[0])
		buf := unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), len(words)*8)
		var needed uint32
		err := winQueryInfo(handle, windows.ProcessCommandLineInformation, unsafe.Pointer(&words[0]), uint32(len(buf)), &needed)
		if err == nil {
			return decodeCommandLine(buf)
		}
		if !commandLineBufferTooSmall(err) || len(buf) >= maxCommandLineBytes {
			return "", err
		}
		next := len(buf) * 2
		if needed > uint32(len(buf)) && needed <= uint32(maxCommandLineBytes) && int(needed) > next {
			next = int(needed)
		}
		if next > maxCommandLineBytes {
			next = maxCommandLineBytes
		}
		words = make([]uint64, (next+7)/8)
	}
}

func commandLineBufferTooSmall(err error) bool {
	if err == windows.STATUS_INFO_LENGTH_MISMATCH {
		return true
	}
	if err == windows.STATUS_BUFFER_TOO_SMALL {
		return true
	}
	if err == windows.STATUS_BUFFER_OVERFLOW {
		return true
	}
	return false
}

func decodeCommandLine(buf []byte) (string, error) {
	header := int(unsafe.Sizeof(windows.NTUnicodeString{}))
	if len(buf) < header {
		return "", errors.New("short process command line")
	}
	raw := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
	if raw.Length == 0 {
		return "", nil
	}
	if raw.Length%2 != 0 || raw.Buffer == nil {
		return "", errors.New("invalid process command line")
	}
	chars := int(raw.Length / 2)
	start := uintptr(unsafe.Pointer(&buf[0]))
	ptr := uintptr(unsafe.Pointer(raw.Buffer))
	end := ptr + uintptr(raw.Length)
	if ptr < start || end < ptr || end > start+uintptr(len(buf)) {
		return "", errors.New("process command line out of range")
	}
	copied := append([]uint16(nil), unsafe.Slice(raw.Buffer, chars)...)
	return windows.UTF16ToString(copied), nil
}

func queryCreated(handle windows.Handle) (time.Time, error) {
	var created, exited, kernel, user windows.Filetime
	if err := winProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return time.Time{}, err
	}
	return time.Unix(0, created.Nanoseconds()).UTC(), nil
}
