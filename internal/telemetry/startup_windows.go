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
	"context"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 ProcThreadAttributeValue(13, FALSE, TRUE, FALSE).
const procThreadAttributeJobList = 0x2000d

var (
	createStartupJob       = windows.CreateJobObject
	setStartupJobInfo      = windows.SetInformationJobObject
	startGuardedProcess    = createWorkerInJob
	newStartupAttributes   = windows.NewProcThreadAttributeList
	updateStartupAttribute = (*windows.ProcThreadAttributeListContainer).Update
	openStartupNull        = os.OpenFile
	duplicateStartupHandle = windows.DuplicateHandle
	createStartupProcess   = windows.CreateProcess
)

func setKillOnClose(job windows.Handle, flags uint32) error {
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = flags
	var pin runtime.Pinner
	pin.Pin(&info)
	defer pin.Unpin()
	_, err := setStartupJobInfo(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return err
}

// Only the parent holds the unnamed job handle. Even if the CLI exits inside
// CreateProcess, Windows tears down any worker already attached at creation.
func launchGuarded(ctx context.Context, payload []byte) error {
	exe, err := findExecutable()
	if err != nil {
		return err
	}
	read, write, err := openPipe()
	if err != nil {
		return err
	}
	defer read.Close()
	defer write.Close()
	job, err := createStartupJob(nil, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)
	if err := setKillOnClose(job, windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := startGuardedProcess(job, exe, read); err != nil {
		return err
	}
	read.Close() // the worker is now the only pipe reader
	if err := drainHandoff(ctx, job, write, payload); err != nil {
		return err
	}
	// The reader has entered its worker path. Let it finish sending after
	// parent exit. A failed disarm leaves kill-on-close in effect.
	return setKillOnClose(job, 0)
}

func drainHandoff(ctx context.Context, job windows.Handle, write *os.File, payload []byte) error {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		windows.TerminateJobObject(job, 1)
		close(done)
	})
	defer func() {
		if !stop() {
			<-done // callback must not use the job after its handle is closed
		}
	}()
	if _, err := write.Write(payload); err != nil {
		return err
	}
	// On a Windows pipe FlushFileBuffers waits for the reader to consume
	// buffered bytes. A successful small Write alone can precede worker main.
	if err := write.Sync(); err != nil {
		return err
	}
	return ctx.Err()
}

func createWorkerInJob(job windows.Handle, exe string, read *os.File) error {
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	// exe has been checked for embedded NUL; workerArgument is constant.
	cmdline := windows.StringToUTF16Ptr(windows.ComposeCommandLine([]string{exe, workerArgument}))
	nul, err := openStartupNull(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer nul.Close()
	var stdio [3]windows.Handle
	self := windows.CurrentProcess()
	for i, file := range []*os.File{read, nul, nul} {
		err := duplicateStartupHandle(self, windows.Handle(file.Fd()), self, &stdio[i], 0, true, windows.DUPLICATE_SAME_ACCESS)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(stdio[i])
	}

	attrs, err := newStartupAttributes(2)
	if err != nil {
		return err
	}
	defer attrs.Delete()
	if err := updateStartupAttribute(attrs, windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&stdio[0]), unsafe.Sizeof(stdio)); err != nil {
		return err
	}
	if err := updateStartupAttribute(attrs, procThreadAttributeJobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return err
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES | windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	si.StdInput, si.StdOutput, si.StdErr = stdio[0], stdio[1], stdio[2]
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	flags := uint32(detachedFlags | windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	if err := createStartupProcess(app, cmdline, nil, nil, true, flags, nil, nil, &si.StartupInfo, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	return windows.CloseHandle(pi.Process)
}
