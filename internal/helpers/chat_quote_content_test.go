// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageChatQuoteContentPreservesMentionMarkers(t *testing.T) {
	for _, tc := range []struct {
		name string
		ids  []string
		all  bool
	}{
		{"none", nil, false},
		{"member", []string{"one"}, false},
		{"members", []string{"one", "two"}, false},
		{"all", nil, true},
		{"member and all", []string{"one"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "<tag> & \"quoted\"\\path\n下一行"
			for _, id := range tc.ids {
				body += " <@" + id + ">"
			}
			if tc.all {
				body += " <@all>"
			}
			raw := ChatQuoteContent("msg", "source", body, tc.ids, tc.all)
			if strings.Contains(raw, `\u003c`) || strings.Contains(raw, `\u003e`) || strings.Contains(raw, `\u0026`) {
				t.Fatalf("HTML-escaped quote: %s", raw)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"referenceOpenMessageId": "msg", "srcMsgSendOpenDingTalkId": "source", "replyMsgType": "text", "content": body}
			if tc.all {
				want["atAll"] = true
			}
			if len(tc.ids) > 0 {
				var ids []any
				for _, id := range tc.ids {
					ids = append(ids, id)
				}
				want["atOpenDingTalkIds"] = ids
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("quote = %#v, want %#v", got, want)
			}
		})
	}
}
