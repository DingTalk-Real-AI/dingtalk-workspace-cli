// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0.

package errors

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

type foreignFailure struct{}

func (foreignFailure) Error() string         { return "expired" }
func (foreignFailure) ErrorCategory() string { return "auth" }
func (foreignFailure) ExitCode() int         { return 2 }

func TestCrossPlatformCoveragePermissionExitCoderJSON(t *testing.T) {
	var buf bytes.Buffer
	err := fmt.Errorf("page two: %w", &stubExitCoder{code: ExitCodePermission})
	if e := PrintJSON(&buf, err); e != nil {
		t.Fatal(e)
	}
	var wire struct{ Error map[string]any }
	if json.Unmarshal(buf.Bytes(), &wire) != nil || wire.Error["code"] != float64(4) ||
		wire.Error["category"] != "permission" || wire.Error["retryable"] != false {
		t.Fatalf("non-raw permission receipt: %s", buf.String())
	}
}

type incompletePATFixture struct {
	*PATError
	failure *Error
}

func (e incompletePATFixture) IncompleteFailure() *Error { return e.failure }
func (e incompletePATFixture) Unwrap() error             { return e.failure }

func TestCrossPlatformCoverageIncompletePATExitCode(t *testing.T) {
	partial := incompletePATFixture{
		PATError: &PATError{RawJSON: `{"code":"denied"}`},
		failure:  &Error{Category: CategoryAPI, Message: "partial read"},
	}
	for _, err := range []error{partial, fmt.Errorf("wrapped: %w", partial)} {
		if got := ExitCode(err); got != ExitCodePermission {
			t.Errorf("ExitCode(%T) = %d, want %d", err, got, ExitCodePermission)
		}
	}
}

func TestCrossPlatformCoverageCategoryCoderWire(t *testing.T) {
	err := fmt.Errorf("wrapped: %w", foreignFailure{})
	if NormalizeValidation(err) != err {
		t.Fatal("lost foreign category")
	}
	var buf bytes.Buffer
	if e := PrintJSON(&buf, err); e != nil {
		t.Fatal(e)
	}
	var wire struct {
		Error struct {
			Category string
			Code     int
		}
	}
	if e := json.Unmarshal(buf.Bytes(), &wire); e != nil || wire.Error.Category != "auth" || wire.Error.Code != 2 {
		t.Fatalf("%s: %v", buf.String(), e)
	}
}
