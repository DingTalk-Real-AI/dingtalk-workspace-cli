// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
package chatmsg

import (
	"reflect"
	"testing"
)

func TestCrossPlatformCoverageCardModelSummaryProjection(t *testing.T) {
	const raw = " {\"业务\":\"结果 🐳\"}\n "
	const text = "正文\n\n【卡片业务上下文】\n" + raw
	message := map[string]any{"content": text, "cardSummaryForModel": raw}
	row := ProjectMessageV1(message, false)
	if row["text"] != text || row["cardSummaryForModel"] != raw {
		t.Fatal("projection changed server text or context")
	}
	if !reflect.DeepEqual(row, ProjectMessageV1(message, false)) {
		t.Fatal("projection mutated input")
	}
	parent := ProjectMessageV1(map[string]any{"content": "parent", "quotedMessage": message, "forwardMessages": []any{message}}, false)
	if _, present := parent["cardSummaryForModel"]; present {
		t.Fatal("nested context leaked to parent")
	}
	if parent["quotedMessage"].(map[string]any)["cardSummaryForModel"] != raw {
		t.Fatal("quote lost own context")
	}
	forwarded := parent["forwarded"].([]map[string]any)
	if len(forwarded) != 1 || forwarded[0]["cardSummaryForModel"] != raw || forwarded[0]["text"] != text {
		t.Fatal("forward lost own context or changed body")
	}
	for _, value := range []any{nil, "", "\t\n\u0085\u00a0\u3000", 42, map[string]any{"context": raw}} {
		got := ProjectMessageV1(map[string]any{"content": text, "cardSummaryForModel": value}, false)
		if _, present := got["cardSummaryForModel"]; present {
			t.Fatal("invalid optional context retained")
		}
		if got["text"] != text {
			t.Fatal("projection parsed context back from text")
		}
	}
	legacy := ProjectMessageV1(map[string]any{"content": text}, false)
	if _, present := legacy["cardSummaryForModel"]; present {
		t.Fatal("absent context inferred from text")
	}
}
