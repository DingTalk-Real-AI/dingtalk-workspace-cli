package main

import (
	"strings"
	"testing"
)

func TestCrossPlatformCoverageLocalSearchTimeMigration(t *testing.T) {
	chat, minutes := "chat/chat.shortcut_search_msg", "minutes/minutes.shortcut_search"
	for _, test := range []struct {
		canonical, cli, name string
		allowed              bool
	}{
		{chat, "chat +search-msg", "start", true},
		{chat, "chat +search-msg", "start-time", true},
		{chat, "chat +search-msg", "end", true},
		{chat, "chat +search-msg", "end-time", true},
		{minutes, "minutes +search", "start", true},
		{minutes, "minutes +search", "end", true},
		{chat, "chat +search-msg", "other-time", false},
		{minutes, "minutes +search", "start-time", false},
		{"chat/chat.shortcut_at_me", "chat +search-msg", "start", false},
		{chat, "chat +other", "start", false},
	} {
		t.Run(test.canonical+"/"+test.cli+"/"+test.name, func(t *testing.T) {
			old, next := localSearchTimeFixture(test.cli, test.name)
			failures := checkToolCompatibility(test.canonical, old, next)
			if (len(failures) == 0) != test.allowed {
				t.Fatalf("expected allowed=%v, diagnostics=%v", test.allowed, failures)
			}
			if failures := checkToolCompatibility(test.canonical, next, old); len(failures) == 0 {
				t.Fatal("reverse migration accepted")
			}
		})
	}
	for name, mutate := range map[string]func(*parameterSchema){
		"missing":         func(p *parameterSchema) { p.AnyOf = `[{"format":"date"},{"format":"date-time"}]` },
		"extra":           func(p *parameterSchema) { p.AnyOf = strings.TrimSuffix(p.AnyOf, "]") + `,{"format":"uri"}]` },
		"wildcard":        func(p *parameterSchema) { p.AnyOf = `[{"format":"date"},{"format":"date-time"},{"pattern":".*"}]` },
		"top-level":       func(p *parameterSchema) { p.Format = "date-time" },
		"type":            func(p *parameterSchema) { p.Type = `"integer"` },
		"property":        func(p *parameterSchema) { p.Property = "other" },
		"property-source": func(p *parameterSchema) { p.PropertySource = "other" },
		"required":        func(p *parameterSchema) { p.Required = true },
		"default":         func(p *parameterSchema) { p.Default = `"now"` },
		"enum":            func(p *parameterSchema) { p.Enum = []string{"today"} },
	} {
		t.Run(name, func(t *testing.T) {
			old, next := localSearchTimeFixture("chat +search-msg", "start")
			p := next.Parameters["start"]
			mutate(&p)
			next.Parameters["start"] = p
			if compatibleReviewedLocalSearchTime(chat, "start", old, next) {
				t.Fatal("altered shape received a reviewed exception")
			}
			if failures := checkToolCompatibility(chat, old, next); len(failures) == 0 {
				t.Fatal("altered shape passed compatibility checker")
			}
		})
	}
}

func localSearchTimeFixture(cli, name string) (toolSchema, toolSchema) {
	old := parameterSchema{Type: `"string"`, Property: "time", Format: "date-time"}
	next := old
	next.Format, next.AnyOf = "", localSearchTimeAlternatives
	return toolSchema{PrimaryCLIPath: cli, Parameters: map[string]parameterSchema{name: old}},
		toolSchema{PrimaryCLIPath: cli, Parameters: map[string]parameterSchema{name: next}}
}
