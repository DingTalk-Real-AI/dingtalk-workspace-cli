// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package minutesdata

import (
	"context"
	"fmt"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
)

// TranscriptCaller fetches one transcript page for the supplied nextToken.
// The empty token means the first page.
type TranscriptCaller func(ctx context.Context, nextToken string) (map[string]any, error)

// TranscriptResult is the complete or partial result of transcript pagination.
type TranscriptResult struct {
	Paragraphs     []map[string]any
	Pages          int
	Duplicates     int
	Complete       bool
	NextToken      string
	FailurePage    int
	FailureMessage string
	StopReason     paging.StopReason
	Warnings       []string
}

// CollectTranscript follows hasNext/nextToken, de-duplicates paragraphs and
// fails closed on cursor drift. When a later call fails it returns the partial
// paragraphs plus the error so callers can publish an honest recovery ledger.
func CollectTranscript(ctx context.Context, call TranscriptCaller, initialToken string, singlePage bool, maxPages int) (TranscriptResult, error) {
	if call == nil {
		return TranscriptResult{}, fmt.Errorf("minutes transcript caller is nil")
	}
	if maxPages <= 0 {
		maxPages = 1000
	}
	var duplicates int
	seen := map[string]bool{}
	read := paging.FetchAll(ctx, func(ctx context.Context, token string) (paging.Page, error) {
		data, err := call(ctx, token)
		if err != nil {
			return paging.Page{}, err
		}
		page, err := ParseTranscriptPage(data)
		if err != nil {
			return paging.Page{StopReason: paging.StopInvalidPagination}, err
		}
		out := paging.Page{
			NextCursor: page.NextToken,
			Exhausted:  page.HasMoreKnown && !page.HasMore,
			RawCount:   len(page.Items),
		}
		// The transcript API can omit both fields on its last page. An
		// empty first page still needs an explicit end marker.
		if !page.HasMoreKnown && page.NextToken == "" {
			out.Exhausted = len(page.Items) > 0 || token != ""
		}
		for _, item := range page.Items {
			key, err := StableItemKey(item)
			if err != nil {
				return paging.Page{StopReason: paging.StopBadItems}, err
			}
			if seen[key] {
				duplicates++
				continue
			}
			seen[key] = true
			out.Records = append(out.Records, item)
		}
		return out, nil
	}, paging.Options{InitialCursor: initialToken, SinglePage: singlePage, PageLimit: maxPages})

	result := TranscriptResult{
		Pages:      read.Pages,
		Duplicates: duplicates,
		Complete:   read.Complete,
		NextToken:  read.LastCursor,
		StopReason: read.StopReason,
		Warnings:   read.Warnings,
	}
	for _, item := range read.Records {
		result.Paragraphs = append(result.Paragraphs, item.(map[string]any))
	}
	if read.Complete || read.StopReason == paging.StopSinglePage {
		return result, nil
	}
	err := read.Err
	if read.StopReason == paging.StopDeadline && read.Pages == 0 {
		err = apperrors.NewAPI("读取第一页逐字稿前已到时限",
			apperrors.WithOperation("minutes/get_minutes_transcription"),
			apperrors.WithReason("timeout"), apperrors.WithRetryable(true),
			apperrors.WithCause(err))
	}
	if err == nil {
		err = fmt.Errorf("minutes transcript stopped without proof of exhaustion: %s", read.StopReason)
	}
	result.FailurePage, result.FailureMessage = read.FailurePage(), err.Error()
	return result, err
}

// TranscriptPayload converts a pagination result into the stable public view.
func TranscriptPayload(taskUUID, direction string, result TranscriptResult) map[string]any {
	paragraphs := make([]any, 0, len(result.Paragraphs))
	for _, paragraph := range result.Paragraphs {
		paragraphs = append(paragraphs, paragraph)
	}
	payload := map[string]any{
		"taskUuid":       taskUUID,
		"direction":      direction,
		"complete":       result.Complete,
		"pages":          result.Pages,
		"stopReason":     string(result.StopReason),
		"warnings":       append([]string{}, result.Warnings...),
		"paragraphCount": len(paragraphs),
		"duplicateCount": result.Duplicates,
		"paragraphList":  paragraphs,
	}
	if result.NextToken != "" {
		payload["nextToken"] = result.NextToken
	}
	if result.FailurePage > 0 {
		payload["failurePage"] = result.FailurePage
	}
	if result.FailureMessage != "" {
		payload["failure"] = result.FailureMessage
	}
	return payload
}
