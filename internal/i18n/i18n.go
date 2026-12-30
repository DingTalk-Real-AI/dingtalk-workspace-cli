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

// Package i18n provides lightweight internationalization for the DWS CLI.
//
// At startup call Init() (or let the package auto-init via the init function).
// Use T("key") to get a translated string, or Tf("key", args...) for formatted
// translations with fmt.Sprintf-style placeholders.
//
// The active language is resolved from the DWS_LANG environment variable first,
// then falls back to the LANG environment variable. If neither is set or the
// selected value does not match a supported locale, "zh" (Simplified Chinese)
// is used as the default.
//
// Message catalogs are stored as JSON files under locales/ and embedded at
// compile time via go:embed.
//
// Supported locales:
//   - "en" — English
//   - "zh" — Simplified Chinese (default)
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/configmeta"
	"golang.org/x/text/language"
)

func init() {
	configmeta.Register(configmeta.ConfigItem{
		Name:         "DWS_LANG",
		Category:     configmeta.CategoryCore,
		Description:  "界面语言 (en/zh)，回退到 LANG",
		DefaultValue: "zh",
		Example:      "zh",
	})
}

//go:embed locales/*.json
var localeFS embed.FS

// lang is the resolved language tag for the current session.
var (
	lang      language.Tag
	langStr   string
	once      sync.Once
	enCatalog map[string]string
	zhCatalog map[string]string
)

func init() {
	Init()
}

// Init resolves the active locale from environment variables and loads
// the message catalogs from embedded JSON files. Safe to call multiple
// times; only the first call takes effect.
func Init() {
	once.Do(func() {
		enCatalog = loadCatalog("en")
		zhCatalog = loadCatalog("zh")

		raw := strings.TrimSpace(os.Getenv("DWS_LANG"))
		if raw == "" {
			raw = strings.TrimSpace(os.Getenv("LANG"))
		}
		setLangFromRaw(raw)
	})
}

// SetLang overrides the active locale. Intended for testing.
func SetLang(tag string) {
	setLangFromRaw(tag)
}

// LangPinnedByEnv reports whether DWS_LANG explicitly pinned the locale. A
// locale inherited from LANG is not pinned, so English-first flows may
// override it.
func LangPinnedByEnv() bool {
	return strings.TrimSpace(os.Getenv("DWS_LANG")) != ""
}

// PushLang overrides the active locale and returns a function restoring the
// previous one.
func PushLang(tag string) func() {
	previous := langStr
	setLangFromRaw(tag)
	return func() { setLangFromRaw(previous) }
}

func setLangFromRaw(raw string) {
	langStr = NormalizeLang(raw)
	if langStr == "en" {
		lang = language.English
	} else {
		lang = language.Chinese
	}
}

// NormalizeLang maps a locale string (such as "en_US.UTF-8" or "zh-CN") to one
// of the supported catalog tags ("en" or "zh").
func NormalizeLang(raw string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "en") {
		return "en"
	}
	return "zh"
}

// Lang returns the current language tag string ("en" or "zh").
func Lang() string {
	return langStr
}

// LangTag returns the resolved language.Tag.
func LangTag() language.Tag {
	return lang
}

// T returns the translated string for the given message key.
// If the key is not found in the active catalog, the key itself is returned.
func T(key string) string {
	return TFor(langStr, key)
}

// TFor returns the translated string for the given locale tag without changing
// the process-wide language.
func TFor(tag, key string) string {
	tag = NormalizeLang(tag)
	catalog := catalogForLang(tag)
	if msg, ok := catalog[key]; ok {
		return msg
	}
	// Fallback: try English catalog
	if tag != "en" {
		if msg, ok := enCatalog[key]; ok {
			return msg
		}
	}
	return key
}

// Tf returns a formatted translated string. The key is looked up in the
// active message catalog and the result is passed through fmt.Sprintf with
// the provided arguments.
func Tf(key string, args ...any) string {
	return fmt.Sprintf(T(key), args...)
}

// TfFor formats a translated string for the given locale tag without changing
// the process-wide language.
func TfFor(tag, key string, args ...any) string {
	return fmt.Sprintf(TFor(tag, key), args...)
}

func catalogForLang(l string) map[string]string {
	switch l {
	case "zh":
		return zhCatalog
	default:
		return enCatalog
	}
}

func loadCatalog(lang string) map[string]string {
	data, err := localeFS.ReadFile("locales/" + lang + ".json")
	if err != nil {
		return map[string]string{}
	}
	return parseCatalog(data)
}

func parseCatalog(data []byte) map[string]string {
	var catalog map[string]string
	if err := json.Unmarshal(data, &catalog); err != nil {
		return map[string]string{}
	}
	return catalog
}
