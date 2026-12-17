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

package smart

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestCrossPlatformCoverageSmartMessageEmotion(t *testing.T) {
	for _, fields := range []map[string]any{
		{"isEmotion": true, "emotionType": "SYSTEM"},
		{"isEmotion": true, "emotionType": "CUSTOM"},
		{"isEmotion": true}, {}, {"isEmotion": false},
		{"emotionType": "FUTURE"}, {"isEmotion": nil, "emotionType": nil},
	} {
		message := map[string]any{"openMessageId": "m", "sender": "u", "createTime": "t", "content": "body"}
		for key, value := range fields {
			message[key] = value
		}
		for name, project := range map[string]func(map[string]any) map[string]any{
			"at-me":         atMeProject,
			"search":        searchMsgProject,
			"chat-messages": projectChatMessage,
		} {
			t.Run(name, func(t *testing.T) {
				for _, row := range []map[string]any{
					project(message),
					project(map[string]any{"forwardMessages": []any{message}})["forwarded"].([]map[string]any)[0],
					project(map[string]any{"quotedMessage": message})["quotedMessage"].(map[string]any),
				} {
					for _, key := range []string{"isEmotion", "emotionType"} {
						got, present := row[key]
						want, wanted := fields[key]
						if present != wanted || !reflect.DeepEqual(got, want) {
							t.Fatalf("%s: row=%#v; upstream=%#v", key, row, fields)
						}
					}
					if row["messageId"] != "m" || row["sender"] != "u" || row["text"] != "body" {
						t.Fatalf("existing fields changed: %#v", row)
					}
				}
			})
		}
	}
}

func TestCrossPlatformCoverageMessageEmotionResultDeclaration(t *testing.T) {
	for _, result := range []json.RawMessage{ChatMessages.Contract.Result.DataSchema, SearchMsg.Contract.Result.DataSchema} {
		var schema map[string]any
		if err := json.Unmarshal(result, &schema); err != nil {
			t.Fatal(err)
		}
		message := schema["properties"].(map[string]any)["messages"].(map[string]any)["items"].(map[string]any)
		props := message["properties"].(map[string]any)
		for _, key := range []string{"isEmotion", "emotionType"} {
			field, ok := props[key].(map[string]any)
			if !ok {
				t.Fatalf("missing %s", key)
			}
			description, _ := field["description"].(string)
			if !strings.Contains(description, "独立原值透传") || !strings.Contains(description, "null") {
				t.Fatalf("missing raw/null contract for %s", key)
			}
			for _, attr := range []string{"type", "enum", "default", "const"} {
				if _, constrained := field[attr]; constrained {
					t.Fatalf("%s must permit absent/null/raw/unknown values", key)
				}
			}
			required, _ := message["required"].([]any)
			for _, name := range required {
				if name == key {
					t.Fatalf("%s must be optional", key)
				}
			}
		}
	}
}
