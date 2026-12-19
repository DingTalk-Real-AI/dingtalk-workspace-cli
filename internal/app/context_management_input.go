// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/jsonutil"
)

var (
	contextManagementKey     = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,128}$`)
	contextManagementGrantID = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,64}$`)
	contextManagementUID     = regexp.MustCompile(`^[1-9][0-9]*$`)
)

func contextManagementInputError(message string) error {
	return apperrors.NewValidation(message, apperrors.WithReason("context_management_input_invalid"))
}

// Keep identifiers as strings all the way to the trusted HSF mapping.
func contextACLBindings(raw string) (any, error) {
	invalid := contextManagementInputError("bindings 需为 1～50 条不重复的授权。每条提供 principal.type、principal.id、spaceRole 和 contentVisibility")
	if err := jsonutil.RejectDuplicateObjectKeys([]byte(raw)); err != nil {
		return nil, invalid
	}
	type binding struct {
		Principal struct {
			Type string `json:"type"`
			ID   string `json:"id"`
		} `json:"principal"`
		SpaceRole         string `json:"spaceRole"`
		ContentVisibility string `json:"contentVisibility"`
	}
	var bindings []binding
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&bindings); err != nil || len(bindings) < 1 || len(bindings) > 50 {
		return nil, invalid
	}

	seen := map[string]bool{}
	value := make([]any, 0, len(bindings))
	for _, entry := range bindings {
		principal := entry.Principal
		key := principal.Type + ":" + principal.ID
		if !slices.Contains(contextACLPrincipalTypes, principal.Type) || !contextManagementUID.MatchString(principal.ID) ||
			!slices.Contains(contextACLRoleValues, entry.SpaceRole) ||
			!slices.Contains(contextACLVisibilityValues, entry.ContentVisibility) || seen[key] {
			return nil, invalid
		}
		if _, err := strconv.ParseInt(principal.ID, 10, 64); err != nil {
			return nil, invalid
		}
		value = append(value, map[string]any{
			"principal":         map[string]any{"type": principal.Type, "id": principal.ID},
			"spaceRole":         entry.SpaceRole,
			"contentVisibility": entry.ContentVisibility,
		})
		seen[key] = true
	}
	return value, nil
}

func contextManagementVersionInput(raw string) (any, error) {
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return nil, contextManagementInputError("预期版本必须为保留完整精度的非负 64 位整数")
	}
	return value, nil
}

func contextManagementVersion(raw any) (int64, bool) {
	// Structured MCP objects can already have passed through a float decoder.
	// Beyond the exact integer range, fail rather than submit a rounded version.
	if n, ok := raw.(float64); ok {
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 9007199254740991 || math.Trunc(n) != n {
			return 0, false
		}
		return int64(n), true
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return 0, false
	}
	version, err := strconv.ParseInt(string(encoded), 10, 64)
	return version, err == nil && version >= 0
}
