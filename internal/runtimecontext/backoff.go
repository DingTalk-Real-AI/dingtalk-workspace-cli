// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package runtimecontext

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	backoffFormatVersion = 1
	backoffMaxFileBytes  = 4096
	maxBackoffDuration   = 1 * time.Hour
)

var backoffSchedule = [...]time.Duration{
	1 * time.Minute,
	5 * time.Minute,
	15 * time.Minute,
	1 * time.Hour,
}

// umidBackoffRecord stores non-sensitive failure metadata across CLI
// invocations so persistent initialization failures cool down exponentially.
// Sensitive token values and fingerprints are never persisted.
type umidBackoffRecord struct {
	Version             int    `json:"version"`
	PayloadVersion      string `json:"payload_version"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	NextRetryAtUnix     int64  `json:"next_retry_at_unix"`
	LastErrorAtUnix     int64  `json:"last_error_at_unix"`
	LastState           State  `json:"last_state"`
	LastErrorCategory   string `json:"last_error_category"`
	LastErrorCode       int32  `json:"last_error_code"`
	HasLastErrorCode    bool   `json:"has_last_error_code"`
}

type backoffStore struct {
	pathFunc func() (string, bool)
	now      func() time.Time
}

var defaultBackoffStore = &backoffStore{
	pathFunc: defaultBackoffFilePath,
	now:      time.Now,
}

func defaultBackoffFilePath() (string, bool) {
	cacheDir, err := userCacheDir()
	if err != nil || cacheDir == "" {
		return "", false
	}
	return filepath.Join(cacheDir, "dws", "runtime-context", "umid-backoff.json"), true
}

func backoffDurationForFailures(failures int) time.Duration {
	if failures <= 1 {
		return backoffSchedule[0]
	}
	if failures >= len(backoffSchedule) {
		return backoffSchedule[len(backoffSchedule)-1]
	}
	return backoffSchedule[failures-1]
}

func shouldRecordBackoff(result Result) bool {
	if result.State != StateError && result.State != StateTimeout {
		return false
	}
	switch result.ErrorCategory {
	case "callback_failed", "initialization_timeout", "invalid_value", "initialization_rejected":
		return true
	default:
		return false
	}
}

func (s *backoffStore) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *backoffStore) filePath() (string, bool) {
	if s == nil || s.pathFunc == nil {
		return "", false
	}
	return s.pathFunc()
}

// load inspects the backoff file using Lstat first. When the file is absent
// (the steady-state hot path), it returns exists=false with a single Lstat and
// no directory or file mutations. Non-regular files (such as symlinks) are
// rejected and never overwritten or removed.
func (s *backoffStore) load() (record umidBackoffRecord, valid bool, fileExists bool) {
	path, ok := s.filePath()
	if !ok {
		return umidBackoffRecord{}, false, false
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return umidBackoffRecord{}, false, false
		}
		return umidBackoffRecord{}, false, false
	}
	if !info.Mode().IsRegular() {
		return umidBackoffRecord{}, false, false
	}
	if info.Size() <= 0 || info.Size() > backoffMaxFileBytes {
		return umidBackoffRecord{}, false, true
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return umidBackoffRecord{}, false, true
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return umidBackoffRecord{}, false, true
	}
	if !isValidBackoffRecord(record) {
		return umidBackoffRecord{}, false, true
	}
	return record, true, true
}

func isValidBackoffRecord(record umidBackoffRecord) bool {
	if record.Version != backoffFormatVersion || record.PayloadVersion != PayloadVersion {
		return false
	}
	if record.ConsecutiveFailures < 1 {
		return false
	}
	if record.LastState != StateError && record.LastState != StateTimeout {
		return false
	}
	return record.LastErrorCategory != ""
}

// isInCooldown reports whether now falls within the record's active retry
// window. A clock rollback placing next_retry_at more than maxBackoffDuration
// in the future invalidates the cooldown so calls are not stuck indefinitely.
func (s *backoffStore) isInCooldown(record umidBackoffRecord) bool {
	now := s.currentTime()
	nextRetryAt := time.Unix(record.NextRetryAtUnix, 0)
	if !now.Before(nextRetryAt) {
		return false
	}
	if nextRetryAt.Sub(now) > maxBackoffDuration {
		return false
	}
	return true
}

func (s *backoffStore) recordFailure(result Result) {
	if !shouldRecordBackoff(result) {
		return
	}
	path, ok := s.filePath()
	if !ok {
		return
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return
	}

	failures := 1
	if prev, valid, _ := s.load(); valid {
		failures = prev.ConsecutiveFailures + 1
	}

	now := s.currentTime()
	delay := backoffDurationForFailures(failures)
	record := umidBackoffRecord{
		Version:             backoffFormatVersion,
		PayloadVersion:      PayloadVersion,
		ConsecutiveFailures: failures,
		NextRetryAtUnix:     now.Add(delay).Unix(),
		LastErrorAtUnix:     now.Unix(),
		LastState:           result.State,
		LastErrorCategory:   result.ErrorCategory,
		LastErrorCode:       result.callbackCode,
		HasLastErrorCode:    result.hasCallbackCode,
	}
	data, err := json.Marshal(record)
	if err != nil || len(data) > backoffMaxFileBytes {
		return
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmpFile, err := os.CreateTemp(dir, ".umid-backoff-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
	}
}

func (s *backoffStore) clear() {
	path, ok := s.filePath()
	if !ok {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	_ = os.Remove(path)
}
