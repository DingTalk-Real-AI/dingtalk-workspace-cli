// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package conference

import "testing"

func TestCrossPlatformCoverageParseMemberPageReceiptDirectDTO(t *testing.T) {
	raw := `{"conferenceId":"room-1","roomCode":"123456789","meetingStatus":"ONGOING","totalCount":3,"hasMore":true,"nextToken":"tok-next","members":[{"openDingTalkId":"oid-1","nickname":"Alice"},{"openDingTalkId":"oid-2","nickname":"Bob"}]}`
	receipt, err := ParseMemberPageReceipt(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if receipt.Failed {
		t.Fatalf("unexpected failure: %#v", receipt)
	}
	if !receipt.HasMemberCount || receipt.MemberCount != 2 {
		t.Fatalf("member count = (%v, %d), want (true, 2)", receipt.HasMemberCount, receipt.MemberCount)
	}
	if receipt.EndpointExhausted || receipt.NextToken != "tok-next" {
		t.Fatalf("pagination = (exhausted=%v, next=%q), want (false, tok-next)", receipt.EndpointExhausted, receipt.NextToken)
	}
	dataMap, ok := receipt.Data.(map[string]any)
	if !ok {
		t.Fatalf("receipt.Data type = %T, want map[string]any", receipt.Data)
	}
	if members, ok := dataMap["members"].([]any); !ok || len(members) != 2 {
		t.Fatalf("receipt.Data.members = %#v, want 2 items", dataMap["members"])
	}
}

func TestCrossPlatformCoverageParseMemberPageReceiptNestedEnvelopeUnwrapsToFlatDTO(t *testing.T) {
	raw := `{"success":true,"result":{"conferenceId":"room-2","roomCode":"987654321","meetingStatus":"ENDED","totalCount":0,"hasMore":false,"nextToken":null,"members":[]}}`
	receipt, err := ParseMemberPageReceipt(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if receipt.Failed || !receipt.HasMemberCount || receipt.MemberCount != 0 || !receipt.EndpointExhausted || receipt.NextToken != "" {
		t.Fatalf("unexpected receipt: %#v", receipt)
	}
	dataMap, ok := receipt.Data.(map[string]any)
	if !ok {
		t.Fatalf("receipt.Data type = %T, want map[string]any", receipt.Data)
	}
	if _, hasResult := dataMap["result"]; hasResult {
		t.Fatalf("receipt.Data must unwrap nested result envelope: %#v", dataMap)
	}
	if members, ok := dataMap["members"].([]any); !ok || len(members) != 0 {
		t.Fatalf("receipt.Data.members = %#v, want empty array", dataMap["members"])
	}
	if dataMap["conferenceId"] != "room-2" || dataMap["meetingStatus"] != "ENDED" {
		t.Fatalf("receipt.Data metadata mismatch: %#v", dataMap)
	}
}

func TestCrossPlatformCoverageParseMemberPageReceiptOuterMetadataWithNestedPage(t *testing.T) {
	raw := `{"conferenceId":"room-3","roomCode":"111222333","meetingStatus":"ONGOING","result":{"members":[{"openDingTalkId":"oid-1","nickname":"Alice"}],"hasMore":true,"nextToken":"tok-3"}}`
	receipt, err := ParseMemberPageReceipt(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if receipt.Failed || !receipt.HasMemberCount || receipt.MemberCount != 1 || receipt.EndpointExhausted || receipt.NextToken != "tok-3" {
		t.Fatalf("unexpected receipt: %#v", receipt)
	}
	dataMap, ok := receipt.Data.(map[string]any)
	if !ok {
		t.Fatalf("receipt.Data type = %T, want map[string]any", receipt.Data)
	}
	if dataMap["conferenceId"] != "room-3" || dataMap["roomCode"] != "111222333" || dataMap["meetingStatus"] != "ONGOING" {
		t.Fatalf("outer metadata should be merged into unwrapped page object: %#v", dataMap)
	}
	if members, ok := dataMap["members"].([]any); !ok || len(members) != 1 {
		t.Fatalf("receipt.Data.members = %#v, want 1 item", dataMap["members"])
	}
}

func TestCrossPlatformCoverageParseMemberPageReceiptExplicitFailure(t *testing.T) {
	raw := `{"success":false,"errorCode":"NO_PERMISSION_OPERATION","errorMsg":"no permission"}`
	receipt, err := ParseMemberPageReceipt(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !receipt.Failed || receipt.Code != "NO_PERMISSION_OPERATION" || receipt.Message != "no permission" {
		t.Fatalf("unexpected failure receipt: %#v", receipt)
	}
}

func TestCrossPlatformCoverageParseMemberPageReceiptInvalidInputs(t *testing.T) {
	for _, raw := range []string{
		"",
		"   ",
		"not-json",
		`{"members":[]} trailing`,
		`{"members":[],"members":[]}`,
		"null",
		"[]",
		`{"conferenceId":"room-1"}`,
		`{"members":null,"hasMore":false}`,
		`{"members":{},"hasMore":false}`,
		`{"members":[]}`,
		`{"members":[],"hasMore":"false"}`,
		`{"members":[],"hasMore":true}`,
		`{"members":[],"hasMore":true,"nextToken":"   "}`,
		`{"members":[],"hasMore":false,"nextToken":123}`,
		`{"hasMore":true,"nextToken":"tok-2"}`,
		`{"nextToken":"tok-next"}`,
	} {
		if _, err := ParseMemberPageReceipt(raw); err == nil {
			t.Errorf("expected parse error for %q", raw)
		} else if err.Error() == "" {
			t.Errorf("expected non-empty error message for %q", raw)
		}
	}
}

func TestCrossPlatformCoverageParseMemberPageReceiptNextTokenWithoutHasMore(t *testing.T) {
	receipt, err := ParseMemberPageReceipt(`{"data":{"members":[{"openDingTalkId":"oid-1","nickname":"Alice"}],"nextToken":"tok-2"}}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if receipt.EndpointExhausted || receipt.NextToken != "tok-2" || !receipt.HasMemberCount || receipt.MemberCount != 1 {
		t.Fatalf("unexpected receipt: %#v", receipt)
	}
	dataMap, ok := receipt.Data.(map[string]any)
	if !ok {
		t.Fatalf("receipt.Data type = %T, want map[string]any", receipt.Data)
	}
	if _, hasData := dataMap["data"]; hasData {
		t.Fatalf("receipt.Data must unwrap nested data envelope: %#v", dataMap)
	}
	if members, ok := dataMap["members"].([]any); !ok || len(members) != 1 {
		t.Fatalf("receipt.Data.members = %#v, want 1 item", dataMap["members"])
	}
}
