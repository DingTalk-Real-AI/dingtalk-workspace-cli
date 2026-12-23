// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package contract

import (
	"fmt"
	"math"
)

// IntBoundsSpec leaves unknown values absent. Zero can be meaningful, e.g.
// a max-items default of zero switches off an aggregate item cap.
type IntBoundsSpec struct {
	Default *int64 `json:"default,omitempty"`
	Min     *int64 `json:"min,omitempty"`
	Max     *int64 `json:"max,omitempty"`
}

type AutoPageBounds struct {
	EnableParameter    string         `json:"enable_parameter,omitempty"`
	PageLimitParameter string         `json:"page_limit_parameter,omitempty"`
	PageLimit          *IntBoundsSpec `json:"page_limit,omitempty"`
	MaxItemsParameter  string         `json:"max_items_parameter,omitempty"`
	MaxItems           *IntBoundsSpec `json:"max_items,omitempty"`
}

// RateLimitSpec describes the service, independently of the operation's
// safety and the client's worker pool. No quota is implied by an omitted field.
type RateLimitSpec struct {
	MaxConcurrency    *int64   `json:"max_concurrency,omitempty"`
	RequestsPerSec    *float64 `json:"requests_per_sec,omitempty"`
	Burst             *int64   `json:"burst,omitempty"`
	MinIntervalMS     *int64   `json:"min_interval_ms,omitempty"`
	Scope             string   `json:"scope,omitempty"`
	RespectRetryAfter *bool    `json:"respect_retry_after,omitempty"`
}

func (r *RateLimitSpec) Validate() error {
	if r.MaxConcurrency == nil && r.RequestsPerSec == nil && r.Burst == nil && r.MinIntervalMS == nil && r.RespectRetryAfter == nil {
		return fmt.Errorf("rate_limit requires at least one known limit or retry policy")
	}
	if r.MaxConcurrency != nil && *r.MaxConcurrency <= 0 || r.Burst != nil && *r.Burst <= 0 || r.MinIntervalMS != nil && *r.MinIntervalMS <= 0 ||
		r.RequestsPerSec != nil && (*r.RequestsPerSec <= 0 || math.IsNaN(*r.RequestsPerSec) || math.IsInf(*r.RequestsPerSec, 0)) {
		return fmt.Errorf("rate_limit must contain finite positive limits")
	}
	return nil
}

func (b *IntBoundsSpec) valid(minimum int64) bool {
	if b == nil {
		return true
	}
	if b.Min != nil {
		if *b.Min < minimum {
			return false
		}
		minimum = *b.Min
	}
	return (b.Min != nil || b.Max != nil || b.Default != nil) &&
		(b.Max == nil || *b.Max >= minimum) &&
		(b.Default == nil || *b.Default >= minimum && (b.Max == nil || *b.Default <= *b.Max))
}

func copyScalar[T any](v *T) *T {
	if v == nil {
		return nil
	}
	return new(*v)
}

func (r *RateLimitSpec) Clone() *RateLimitSpec {
	if r == nil {
		return nil
	}
	return &RateLimitSpec{MaxConcurrency: copyScalar(r.MaxConcurrency), RequestsPerSec: copyScalar(r.RequestsPerSec), Burst: copyScalar(r.Burst), MinIntervalMS: copyScalar(r.MinIntervalMS), Scope: r.Scope, RespectRetryAfter: copyScalar(r.RespectRetryAfter)}
}

func (b *IntBoundsSpec) clone() *IntBoundsSpec {
	if b == nil {
		return nil
	}
	return &IntBoundsSpec{Default: copyScalar(b.Default), Min: copyScalar(b.Min), Max: copyScalar(b.Max)}
}

func (p *PaginationSpec) Clone() *PaginationSpec {
	if p == nil {
		return nil
	}
	out := *p
	out.PageSize = p.PageSize.clone()
	if a := p.AutoPage; a != nil {
		out.AutoPage = new(*a)
		out.AutoPage.PageLimit = a.PageLimit.clone()
		out.AutoPage.MaxItems = a.MaxItems.clone()
	}
	return &out
}
