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

package chatmsg

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

func TestCrossPlatformCoverageMessageEmotionProjection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields map[string]any
	}{
		{"system", map[string]any{"isEmotion": true, "emotionType": "SYSTEM"}},
		{"custom", map[string]any{"isEmotion": true, "emotionType": "CUSTOM"}},
		{"unknown", map[string]any{"isEmotion": true}},
		{"ordinary", map[string]any{}},
		{"legacy_false", map[string]any{"isEmotion": false}},
		{"type_only", map[string]any{"emotionType": "FUTURE"}},
		{"independent", map[string]any{"isEmotion": false, "emotionType": "CUSTOM"}},
		{"raw_values", map[string]any{"isEmotion": "false", "emotionType": ""}},
		{"explicit_null", map[string]any{"isEmotion": nil, "emotionType": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := map[string]any{"openMessageId": "m", "msgType": "image", "content": "body"}
			for key, value := range tc.fields {
				message[key] = value
			}
			before, _ := json.Marshal(message)
			for _, includeReactions := range []bool{true, false} {
				for _, row := range []map[string]any{
					ProjectMessageV1(message, includeReactions),
					QuotedMessage(map[string]any{"quotedMessage": message}),
				} {
					// Check the serialized wire shape, including absent versus null.
					encoded, err := json.Marshal(row)
					if err != nil {
						t.Fatal(err)
					}
					var wire map[string]any
					if err := json.Unmarshal(encoded, &wire); err != nil {
						t.Fatal(err)
					}
					for _, key := range []string{"isEmotion", "emotionType"} {
						got, present := wire[key]
						want, wanted := tc.fields[key]
						if present != wanted || !reflect.DeepEqual(got, want) {
							t.Fatalf("%s = %#v, present=%v; want %#v, present=%v", key, got, present, want, wanted)
						}
					}
					if wire["messageId"] != "m" || wire["text"] != "body" || wire["messageType"] != "image" {
						t.Fatalf("existing fields changed: %#v", wire)
					}
				}
			}
			after, _ := json.Marshal(message)
			if string(before) != string(after) {
				t.Fatal("projection mutated upstream message")
			}
		})
	}
	for _, key := range []string{"isEmotion", "emotionType"} {
		if !slices.Contains(CurrentMessageResultContract().MessageFields, key) {
			t.Errorf("message contract omits %s", key)
		}
	}
}

func TestCrossPlatformCoverageMessageEmotionNesting(t *testing.T) {
	message := map[string]any{
		"isEmotion":     false,
		"quotedMessage": map[string]any{"isEmotion": true, "emotionType": "SYSTEM"},
		"forwardMessages": []any{
			map[string]any{
				"isEmotion": true, "emotionType": "CUSTOM",
				"quotedMessage": map[string]any{"isEmotion": false},
				"forwardMessages": []any{
					map[string]any{"isEmotion": true},
					map[string]any{"msgType": "image", "content": `{"isEmotion":true,"emotionType":"SYSTEM"}`},
				},
			},
		},
	}
	row := ProjectMessageV1(message, true)
	if row["isEmotion"] != false || row["emotionType"] != nil {
		t.Fatalf("parent metadata = %#v", row)
	}
	quote := row["quotedMessage"].(map[string]any)
	child := row["forwarded"].([]map[string]any)[0]
	childQuote := child["quotedMessage"].(map[string]any)
	grandchildren := child["forwarded"].([]map[string]any)
	if quote["emotionType"] != "SYSTEM" || child["emotionType"] != "CUSTOM" || childQuote["isEmotion"] != false || grandchildren[0]["isEmotion"] != true {
		t.Fatalf("nested fields lost or inherited: %#v", row)
	}
	for _, nested := range []map[string]any{row, childQuote, grandchildren[0], grandchildren[1]} {
		if _, present := nested["emotionType"]; present {
			t.Fatalf("type inferred or inherited: %#v", nested)
		}
	}
	if _, present := grandchildren[1]["isEmotion"]; present {
		t.Fatal("inferred emotion from image body")
	}
}
