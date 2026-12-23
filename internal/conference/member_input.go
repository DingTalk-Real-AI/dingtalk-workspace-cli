// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

// Package conference owns video-conference payload validation and receipt
// parsing without CLI or transport dependencies.
package conference

import (
	"fmt"
	"strings"
	"unicode"
)

const (
	DefaultMaxResults = 50
	MinMaxResults     = 1
	MaxResultsLimit   = 100
)

// ListMembersRequest holds normalized arguments for conference/list_meeting_members.
type ListMembersRequest struct {
	RoomCode      string
	ConferenceID  string
	NextToken     string
	MaxResults    int
	HasMaxResults bool
}

// NormalizeRoomCode strips whitespace and ASCII hyphens from a meeting room code.
func NormalizeRoomCode(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if unicode.IsSpace(r) || r == '-' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// NewListMembersRequest validates and normalizes list_meeting_members inputs.
func NewListMembersRequest(roomCode, conferenceID, nextToken string, maxResults int, maxResultsChanged bool) (ListMembersRequest, error) {
	if containsControlChar(roomCode) {
		return ListMembersRequest{}, fmt.Errorf("--room-code 不能包含控制字符")
	}
	if containsControlChar(conferenceID) {
		return ListMembersRequest{}, fmt.Errorf("--conference-id 不能包含控制字符")
	}
	if containsControlChar(nextToken) {
		return ListMembersRequest{}, fmt.Errorf("--next-token 不能包含控制字符")
	}

	normalizedRoomCode := NormalizeRoomCode(roomCode)
	if roomCode != "" && normalizedRoomCode == "" {
		return ListMembersRequest{}, fmt.Errorf("--room-code 不能为空或仅包含空格与连字符")
	}
	trimmedConferenceID := strings.TrimSpace(conferenceID)
	trimmedNextToken := strings.TrimSpace(nextToken)

	if normalizedRoomCode == "" && trimmedConferenceID == "" && trimmedNextToken == "" {
		return ListMembersRequest{}, fmt.Errorf("必须至少提供 --room-code、--conference-id 或 --next-token 之一")
	}
	if maxResultsChanged && (maxResults < MinMaxResults || maxResults > MaxResultsLimit) {
		return ListMembersRequest{}, fmt.Errorf("--max-results 必须在 %d 到 %d 之间", MinMaxResults, MaxResultsLimit)
	}

	return ListMembersRequest{
		RoomCode:      normalizedRoomCode,
		ConferenceID:  trimmedConferenceID,
		NextToken:     trimmedNextToken,
		MaxResults:    maxResults,
		HasMaxResults: maxResultsChanged,
	}, nil
}

// Arguments converts the validated request to the MCP tool argument map.
func (r ListMembersRequest) Arguments() map[string]any {
	args := make(map[string]any, 4)
	if r.RoomCode != "" {
		args["roomCode"] = r.RoomCode
	}
	if r.ConferenceID != "" {
		args["conferenceId"] = r.ConferenceID
	}
	if r.NextToken != "" {
		args["nextToken"] = r.NextToken
	}
	if r.HasMaxResults || r.MaxResults > 0 {
		args["maxResults"] = r.MaxResults
	}
	return args
}

func containsControlChar(value string) bool {
	return strings.ContainsAny(value, "\r\n\x00")
}
