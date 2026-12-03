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

package profilemetadata

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ProfileMetadata is the minimal, non-sensitive identity projection exposed to
// telemetry and audit callers. It excludes profile names, client IDs, token
// material, and credential status.
type ProfileMetadata struct {
	UserID   string
	UserName string
	CorpID   string
	CorpName string
}

// ResolveReadOnly resolves one identity exclusively from the
// non-sensitive profiles.json metadata. It deliberately avoids auth locks,
// token stores, Keychain access, migrations, quarantine renames, and writes.
// A missing metadata file or an empty current profile returns (nil, nil).
func ResolveReadOnly(configDir, selector string) (*ProfileMetadata, error) {
	return ResolveReadOnlyWithReader(configDir, selector, os.ReadFile)
}

// ResolveReadOnlyWithReader allows auth's existing filesystem seam to use the
// same reader and pure selection rules without depending on credential code.
func ResolveReadOnlyWithReader(configDir, selector string, readFile func(string) ([]byte, error)) (*ProfileMetadata, error) {
	data, err := readFile(filepath.Join(configDir, "profiles.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read profile metadata: %w", err)
	}

	var cfg ProfilesConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse profile metadata: %w", err)
	}
	if cfg.Version > MaxVersion {
		return nil, fmt.Errorf("profile metadata version %d is newer than supported version %d", cfg.Version, MaxVersion)
	}
	Normalize(&cfg)

	selector = strings.TrimSpace(selector)
	if selector == "" {
		selector = strings.TrimSpace(cfg.CurrentProfile)
		if selector == "" {
			return nil, nil
		}
	}
	profile, _, err := ResolveSelection("", &cfg, selector)
	if err != nil {
		return nil, err
	}
	return &ProfileMetadata{
		UserID:   profile.UserID,
		UserName: profile.UserName,
		CorpID:   profile.CorpID,
		CorpName: profile.CorpName,
	}, nil
}
