// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package runtimecontext

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	MaxAgentJSONBytes = 256 * 1024
	agentTimeout      = 3 * time.Second
)

const (
	AgentUnknown   State = "unknown"
	AgentDegraded  State = "config_degraded"
	AgentInvalid   State = "parse_error"
	AgentOversized State = "oversized"
)

// AgentSnapshot is a process-scoped value, separate from the existing agentcode.
// The SDK object stays private; JSON returns a defensive copy for telemetry only.
type AgentSnapshot struct {
	State         State  `json:"state"`
	ErrorCode     int32  `json:"error_code"`
	ErrorCategory string `json:"error_category,omitempty"`
	AgentID       int64  `json:"agent_id"`
	OS            string `json:"os,omitempty"`
	ExecutionMode string `json:"execution_mode,omitempty"`
	raw           json.RawMessage
}

func (a AgentSnapshot) String() string {
	return fmt.Sprintf("agent collection state=%s code=%d", a.State, a.ErrorCode)
}
func (a AgentSnapshot) GoString() string      { return a.String() }
func (a AgentSnapshot) JSON() json.RawMessage { return append(json.RawMessage(nil), a.raw...) }
func (a AgentSnapshot) clone() AgentSnapshot  { a.raw = a.JSON(); return a }

var errAgentTooLarge = errors.New("agent result exceeds limit")

type agentCollector func(string, string) ([]byte, int32, error)
type agentProvider struct {
	initOnce  sync.Once
	ready     chan struct{}
	cacheDone chan struct{}
	result    AgentSnapshot
	collect   agentCollector
	locate    libraryLocator
	timeout   time.Duration
	useCache  bool
}

var defaultAgentProvider = &agentProvider{collect: collectNativeAgent, locate: defaultCachedLibraryLocator.Resolve, timeout: agentTimeout, useCache: true}

// ResolveAgent collects full_info=0 in the original CLI process once, waiting
// up to the default 3s budget. Native collection runs at most once per process;
// a late valid result still persists to the local agent cache and becomes
// observable to subsequent callers within the same process.
func ResolveAgent() AgentSnapshot { return defaultAgentProvider.resolve() }

// ResolveAgentWithTimeout resolves the process-scoped host-agent snapshot using
// a deterministic local-cache fast path first. On a cache miss, it starts a
// single background native collection and waits up to timeout (non-blocking
// when timeout <= 0). A short timeout returns StateTimeout without cancelling
// the background collection or preventing later callers from observing the
// completed snapshot.
func ResolveAgentWithTimeout(timeout time.Duration) AgentSnapshot {
	return defaultAgentProvider.resolveWithTimeout(timeout)
}

func (p *agentProvider) resolve() AgentSnapshot {
	return p.resolveWithTimeout(p.timeout)
}

func (p *agentProvider) resolveWithTimeout(timeout time.Duration) AgentSnapshot {
	p.ensureStarted()
	if timeout <= 0 {
		<-p.cacheDone
	}
	return p.awaitReady(timeout)
}

func (p *agentProvider) awaitReady(timeout time.Duration) AgentSnapshot {
	select {
	case <-p.ready:
		return p.result.clone()
	default:
	}
	if timeout <= 0 {
		return AgentSnapshot{State: StateTimeout, ErrorCategory: "collection_timeout"}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.ready:
		return p.result.clone()
	case <-timer.C:
		return AgentSnapshot{State: StateTimeout, ErrorCategory: "collection_timeout"}
	}
}

func (p *agentProvider) ensureStarted() {
	p.initOnce.Do(func() {
		p.ready = make(chan struct{})
		p.cacheDone = make(chan struct{})
		useCache := p.useCache
		cacheDisabled := agentCacheDisabled()
		computeKey := agentCacheKey
		resolveAncestry := agentCacheAncestry
		lookupCache := agentCacheLookup
		storeCache := agentCacheStore
		locate := p.locate
		collect := p.collect

		go func() {
			snapshot := AgentSnapshot{State: StateError, ErrorCategory: "native_failed"}
			cacheClosed := false
			closeCache := func() {
				if !cacheClosed {
					cacheClosed = true
					close(p.cacheDone)
				}
			}
			defer func() {
				_ = recover()
				p.result = snapshot
				close(p.ready)
				closeCache()
			}()

			var (
				cacheKey  string
				normChain []ancestorProcess
				exe       agentCacheExeIdentity
			)
			if useCache && !cacheDisabled {
				usedChain := false
				if chain, ok := resolveAncestry(); ok && len(chain) > 0 {
					usedChain = true
					normChain = normalizeAncestryForCache(chain)
					exe = resolveAgentCacheExeIdentity()
					cached, primaryKey, hit := lookupCachedAgentForChainWithIdentity(normChain, exe, lookupCache)
					cacheKey = primaryKey
					if hit {
						snapshot = cached
						return
					}
				}
				if !usedChain && computeKey != nil {
					if key, ok := computeKey(); ok {
						cacheKey = key
						if cached, hit := lookupCache(key); hit {
							snapshot = cached
							return
						}
					}
				}
			}
			closeCache()

			path, err := locate()
			if err != nil {
				snapshot.State, snapshot.ErrorCategory = StateUnavailable, classifyLocationError(err)
				return
			}
			raw, code, err := collect(path, filepath.Join(filepath.Dir(path), "skt.bin"))
			snapshot = parseAgentResult(raw, code, err)
			if useCache && !cacheDisabled && (snapshot.State == StateReady || snapshot.State == AgentUnknown) && snapshot.ErrorCode == 0 && len(snapshot.raw) > 0 {
				keys := resolveAgentCacheStoreKeys(normChain, cacheKey, exe, snapshot)
				if len(keys) > 0 {
					persisted := snapshot.clone()
					for _, key := range keys {
						storeCache(key, persisted)
					}
				}
			}
		}()
	})
}

func parseAgentResult(raw []byte, code int32, collectErr error) AgentSnapshot {
	result := AgentSnapshot{State: StateError, ErrorCode: code}
	if errors.Is(collectErr, errAgentTooLarge) || len(raw) > MaxAgentJSONBytes {
		result.State, result.ErrorCategory = AgentOversized, "json_too_large"
		return result
	}
	if collectErr != nil {
		result.ErrorCategory = classifyStartError(collectErr)
		return result
	}
	if len(raw) == 0 {
		result.ErrorCategory = "empty_result"
		return result
	}
	var fields struct {
		Agent         *int64 `json:"agent"`
		MatchTier     string `json:"match_tier"`
		OS            string `json:"os"`
		ExecutionMode string `json:"execution_mode"`
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &fields) != nil || fields.Agent == nil || *fields.Agent < 0 ||
		(fields.MatchTier != "high" && fields.MatchTier != "guess" && fields.MatchTier != "none") {
		result.State, result.ErrorCategory = AgentInvalid, "invalid_json"
		return result
	}
	result.raw = append(json.RawMessage(nil), raw...)
	switch code {
	case 0:
		result.State = StateReady
		if fields.MatchTier == "none" || *fields.Agent == 0 {
			result.State = AgentUnknown
		} else {
			result.AgentID = *fields.Agent
		}
	case 2002, 2003, 2016:
		result.State, result.ErrorCategory = AgentDegraded, "configuration_failed"
	default:
		result.ErrorCategory = "collection_failed"
		return result
	}
	result.OS, result.ExecutionMode = fields.OS, fields.ExecutionMode
	return result
}
