// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package conference

import (
	"reflect"
	"testing"
)

func TestCrossPlatformCoverageNormalizeRoomCode(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"123 456 789", "123456789"},
		{"123-456-789", "123456789"},
		{" 0012-345\t678 ", "0012345678"},
		{"  - - ", ""},
	}
	for _, tc := range cases {
		if got := NormalizeRoomCode(tc.in); got != tc.want {
			t.Errorf("NormalizeRoomCode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCrossPlatformCoverageNewListMembersRequestValid(t *testing.T) {
	req, err := NewListMembersRequest("123-456 789", "", "", 50, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantArgs := map[string]any{
		"roomCode":   "123456789",
		"maxResults": 50,
	}
	if !reflect.DeepEqual(req.Arguments(), wantArgs) {
		t.Fatalf("Arguments() = %#v, want %#v", req.Arguments(), wantArgs)
	}

	cursorReq, err := NewListMembersRequest("", "conf-1", "tok-1", 0, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantCursorArgs := map[string]any{
		"conferenceId": "conf-1",
		"nextToken":    "tok-1",
	}
	if !reflect.DeepEqual(cursorReq.Arguments(), wantCursorArgs) {
		t.Fatalf("Arguments() = %#v, want %#v", cursorReq.Arguments(), wantCursorArgs)
	}
}

func TestCrossPlatformCoverageNewListMembersRequestValidationErrors(t *testing.T) {
	cases := []struct {
		name              string
		roomCode          string
		conferenceID      string
		nextToken         string
		maxResults        int
		maxResultsChanged bool
	}{
		{"all empty", "", "", "", 0, false},
		{"room code only separators", " - ", "", "", 0, false},
		{"control char in roomCode", "123\n456", "", "", 0, false},
		{"control char in conferenceId", "", "conf\r1", "", 0, false},
		{"control char in nextToken", "", "", "tok\x001", 0, false},
		{"maxResults zero", "123456789", "", "", 0, true},
		{"maxResults negative", "123456789", "", "", -1, true},
		{"maxResults too large", "123456789", "", "", 101, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewListMembersRequest(tc.roomCode, tc.conferenceID, tc.nextToken, tc.maxResults, tc.maxResultsChanged); err == nil {
				t.Fatalf("expected error for case %q", tc.name)
			}
		})
	}
}
