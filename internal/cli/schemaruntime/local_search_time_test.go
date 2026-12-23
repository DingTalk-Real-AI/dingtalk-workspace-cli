// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package schemaruntime

import (
	"reflect"
	"regexp"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli/schemacachepb"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"google.golang.org/protobuf/proto"
)

func TestCrossPlatformCoverageLocalSearchTimeCacheProjection(t *testing.T) {
	union := []contract.FormatAlternative{{Format: "date"}, {Format: "date-time"}, {Pattern: contract.LocalSearchTimePattern}}
	p := ParameterSpec{Name: "start", Aliases: []string{"start-time"}, Type: "string", AnyOf: union}
	full, err := p.ToPayload()
	if err != nil || !IsLocalSearchTimePayload(full["anyOf"]) {
		t.Fatalf("full: %v, %v", full, err)
	}
	if got := CompactParameter(full)["anyOf"]; !reflect.DeepEqual(got, full["anyOf"]) {
		t.Fatalf("compact lost local time union: %v", got)
	}
	legacy := ParameterSpec{Name: "start", Type: "string", AnyOf: union[:2]}
	legacyPayload, err := legacy.ToPayload()
	if err != nil || CompactParameter(legacyPayload)["anyOf"] != nil {
		t.Fatalf("calendar compact projection changed: %v, %v", legacyPayload, err)
	}
	wire, err := proto.Marshal(parametersToProto([]ParameterSpec{p, legacy}))
	if err != nil {
		t.Fatal(err)
	}
	var decoded schemacachepb.ParameterList
	if err := proto.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := rejectUnknownFieldsAndEnums(&decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Items[0].GetAnyOf() != nil || decoded.Items[1].GetAnyOf() == nil {
		t.Fatal("typed cache changed the old format-only encoding")
	}
	warmed, err := parametersFromProto(&decoded)[0].ToPayload()
	if err != nil || !reflect.DeepEqual(full, warmed) {
		t.Fatalf("cache round trip: %v, %v", warmed, err)
	}
	for _, corrupt := range []func(*schemacachepb.ParameterSpec){
		func(p *schemacachepb.ParameterSpec) { p.AnyOf = &schemacachepb.StringList{} },
		func(p *schemacachepb.ParameterSpec) { p.Format = "date-time" },
		func(p *schemacachepb.ParameterSpec) { p.Type = "integer" },
		func(p *schemacachepb.ParameterSpec) {
			p.StringAlternatives.Items[2] = &schemacachepb.StringAlternative{}
		},
		func(p *schemacachepb.ParameterSpec) {
			p.StringAlternatives.Items[2].ProtoReflect().SetUnknown([]byte{0x38, 1})
		},
	} {
		invalid := proto.Clone(decoded.Items[0]).(*schemacachepb.ParameterSpec)
		corrupt(invalid)
		if err := rejectUnknownFieldsAndEnums(invalid); err == nil {
			t.Fatalf("accepted malformed typed union %v", invalid)
		}
	}
	p.AnyOf = []contract.FormatAlternative{{Format: "date"}, {Pattern: ".*"}}
	if _, err := p.ToPayload(); err == nil {
		t.Fatal("renderer accepted an unreviewed pattern")
	}
	if IsLocalSearchTimePayload([]any{full["anyOf"].([]any)[0], false, map[string]any{"pattern": contract.LocalSearchTimePattern}}) {
		t.Fatal("accepted non-object union branch")
	}
}

func TestCrossPlatformCoverageLocalSearchTimePattern(t *testing.T) {
	pattern := regexp.MustCompile(contract.LocalSearchTimePattern)
	for _, value := range []string{"2026-11-20T08:30", "2026-11-20  8:30:00,123", "2026-11-20T08:30:00.123"} {
		if !pattern.MatchString(value) {
			t.Errorf("rejected offsetless time %q", value)
		}
	}
	for _, value := range []string{"2026-11-20", "2026-11-20T24:00", "2026-11-20T08:30:00+08:00", "2026-11-20T08:30:00Z", "2026-11-20\t08:30"} {
		if pattern.MatchString(value) {
			t.Errorf("accepted value in offsetless branch %q", value)
		}
	}
}
