// Opt-in unit-fixture recorder; not imported into the CLI binary.
package calendar_test

import (
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/acceptancecapture"
	"os"
)

func init() {
	if directory := os.Getenv("DWS_CAPTURE_COMMAND_FIXTURES"); directory != "" {
		acceptancecapture.EnableForTest(directory, "internal-shortcut-calendar", os.Getenv("DWS_CAPTURE_COMMAND_INVENTORY"))
	}
}
