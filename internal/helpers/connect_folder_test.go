package helpers

import "testing"

func TestCrossPlatformCoverageConnectFolder(t *testing.T) {
	info := parseFileInbound(map[string]any{"resourceType": "folder", "dentryUuid": "root", "fileName": "docs", "downloadCode": "code"})
	if info.hasActionable() || info.FileName != "docs" {
		t.Fatal(info)
	}
}
