//go:build windows

package upgrade

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

var (
	windowsMoveFileNoReplace = windows.MoveFile
	windowsMoveFileSleep     = time.Sleep
)

// Windows antivirus / minifilter drivers can briefly hold a handle on files
// just written inside a staged Skill directory, making MoveFile return
// ERROR_ACCESS_DENIED or ERROR_SHARING_VIOLATION while destination is absent.
// Retry only that transient contention while preserving strict no-replace
// semantics (an existing destination stops immediately).
func renameSkillPathNoReplaceAtomic(source, destination string) error {
	sourcePtr, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	destinationPtr, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		err = windowsMoveFileNoReplace(sourcePtr, destinationPtr)
		if err == nil || !isWindowsMoveFileBusy(err) || attempt == 10 {
			return err
		}
		if _, statErr := skillPathLstat(destination); !errors.Is(statErr, os.ErrNotExist) {
			return err
		}
		windowsMoveFileSleep(time.Duration(attempt+1) * 20 * time.Millisecond)
	}
}

func isWindowsMoveFileBusy(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// MoveFile without MOVEFILE_REPLACE_EXISTING already refuses an occupied
// destination on every supported Windows version, so there is nothing to
// degrade to.
func isNoReplaceRenameUnsupported(error) bool { return false }
