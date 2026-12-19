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

package chat

import (
	"reflect"
	"testing"
)

func TestCrossPlatformCoverageMessageEmotionReaders(t *testing.T) {
	for _, fields := range []map[string]any{
		{"isEmotion": true, "emotionType": "SYSTEM"},
		{"isEmotion": true, "emotionType": "CUSTOM"},
		{"isEmotion": true}, {}, {"isEmotion": false},
		{"emotionType": "FUTURE"}, {"isEmotion": nil, "emotionType": nil},
	} {
		message := map[string]any{"openMessageId": "m", "senderId": "u", "createTime": "t"}
		for key, value := range fields {
			message[key] = value
		}
		pins := listPinProject(map[string]any{"messages": []any{message}})
		if len(pins) != 1 {
			t.Fatalf("pin count = %d", len(pins))
		}
		for _, row := range []map[string]any{listMessageProjectOne(message), pins[0]} {
			for _, key := range []string{"isEmotion", "emotionType"} {
				got, present := row[key]
				want, wanted := fields[key]
				if present != wanted || !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: row=%#v; upstream=%#v", key, row, fields)
				}
			}
			if row["messageId"] != "m" || row["senderId"] != "u" {
				t.Fatalf("existing fields changed: %#v", row)
			}
		}
	}
	row := listMessageProjectOne(map[string]any{
		"quotedMessage": map[string]any{"isEmotion": true, "emotionType": "SYSTEM"},
		"forwardMessages": []any{map[string]any{
			"isEmotion": true, "emotionType": "CUSTOM",
			"forwardMessages": []any{map[string]any{"isEmotion": false}},
		}},
	})
	if row["quotedMessage"].(map[string]any)["emotionType"] != "SYSTEM" {
		t.Fatalf("quote = %#v", row)
	}
	child := row["forwarded"].([]map[string]any)[0]
	if child["emotionType"] != "CUSTOM" || child["forwarded"].([]map[string]any)[0]["isEmotion"] != false {
		t.Fatalf("forwarded = %#v", child)
	}
	if _, present := row["isEmotion"]; present {
		t.Fatal("child metadata inherited by parent")
	}
}
