// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package runtimecontext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	agentCacheFormatVersion      = 1
	agentCacheMaxDepth           = 16
	agentCacheNormalizedMaxDepth = 6
	agentCacheTTL                = 24 * time.Hour
	agentCacheRefreshWindow      = 12 * time.Hour
	agentCacheTouchInterval      = time.Hour
	agentCacheMaxFileBytes       = MaxAgentJSONBytes + 4096
	disableAgentCacheEnv         = "DWS_DISABLE_AGENT_CACHE"
)

type ancestorProcess struct {
	PID       int    `json:"pid"`
	PPID      int    `json:"ppid"`
	StartTime int64  `json:"start_time"`
	Comm      string `json:"comm"`
}

// cachedAgentRecord stores the validated host-agent snapshot keyed by the
// normalized ancestor process chain (excluding transient wrapper shells).
// With full_info=0, the SDK "process" object describes the matched long-lived
// host agent process rather than the ephemeral dws child process itself.
type cachedAgentRecord struct {
	Version        int             `json:"version"`
	PayloadVersion string          `json:"payload_version"`
	Key            string          `json:"key"`
	CreatedAtUnix  int64           `json:"created_at_unix"`
	ErrorCode      int32           `json:"error_code"`
	Raw            json.RawMessage `json:"raw"`
}

type agentCacheTempFile interface {
	Name() string
	Write([]byte) (int, error)
	Chmod(os.FileMode) error
	Close() error
}

var (
	agentCacheNow        = time.Now
	agentCacheMaxEntries = 64
	agentCacheAncestry   = func() ([]ancestorProcess, bool) {
		return collectProcessAncestry(agentCacheMaxDepth)
	}
	agentCacheKey        func() (string, bool)
	agentCacheLookup     = loadCachedAgentSnapshot
	agentCacheStore      = storeCachedAgentSnapshot
	agentCacheReadFile   = os.ReadFile
	agentCacheCreateTemp = func(dir, pattern string) (agentCacheTempFile, error) {
		return os.CreateTemp(dir, pattern)
	}
	agentCacheRenameFile  = os.Rename
	agentCacheLstat       = os.Lstat
	agentCacheChtimes     = os.Chtimes
	agentCacheFileBusy    = platformAgentCacheFileBusy
	agentCacheRetryDelays = []time.Duration{2 * time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond}
	agentCacheSleep       = time.Sleep
)

func walkProcessAncestry(startPID, maxDepth int, minPID int, selfStartTime int64, lookup func(int) (ancestorProcess, bool)) ([]ancestorProcess, bool) {
	if startPID < minPID || maxDepth <= 0 {
		return nil, false
	}
	chain := make([]ancestorProcess, 0, maxDepth)
	seen := make(map[int]struct{}, maxDepth)
	childStartTime := selfStartTime
	for pid := startPID; len(chain) < maxDepth && pid >= minPID; {
		if _, dup := seen[pid]; dup {
			break
		}
		seen[pid] = struct{}{}
		proc, ok := lookup(pid)
		if !ok {
			break
		}
		if childStartTime > 0 && proc.StartTime > 0 && proc.StartTime > childStartTime {
			break
		}
		chain = append(chain, proc)
		childStartTime = proc.StartTime
		if proc.PPID < minPID || proc.PPID == pid {
			break
		}
		pid = proc.PPID
	}
	if len(chain) == 0 {
		return nil, false
	}
	return chain, true
}

// normalizeAncestryForCache drops immediate transient passthrough wrappers
// (such as ephemeral shells or env/timeout/xargs launchers) when a longer-lived
// ancestor exists above them, so consecutive tool calls from the same host
// agent share one cache key instead of creating a new entry per invocation.
func normalizeAncestryForCache(chain []ancestorProcess) []ancestorProcess {
	for len(chain) > 1 && isTransientWrapper(chain[0].Comm) {
		chain = chain[1:]
	}
	if len(chain) > agentCacheNormalizedMaxDepth {
		return chain[:agentCacheNormalizedMaxDepth]
	}
	return chain
}

func isTransientWrapper(comm string) bool {
	name := strings.ToLower(strings.TrimPrefix(filepath.Base(strings.TrimSpace(comm)), "-"))
	name = strings.TrimSuffix(name, ".exe")
	switch name {
	case "sh", "bash", "zsh", "dash", "ksh", "fish", "csh", "tcsh", "cmd", "powershell", "pwsh",
		"conhost", "openconsole", "winpty-agent", "winpty", "git-bash", "git-cmd",
		"env", "timeout", "gtimeout", "nice", "nohup", "time", "xargs", "stdbuf", "setsid":
		return true
	default:
		return false
	}
}

type agentCacheExeIdentity struct {
	size    int64
	modUnix int64
}

func resolveAgentCacheExeIdentity() agentCacheExeIdentity {
	var id agentCacheExeIdentity
	if executable, err := osExecutable(); err == nil {
		if resolved, err := evalSymlinks(executable); err == nil {
			executable = resolved
		}
		if info, err := os.Stat(executable); err == nil {
			id.size = info.Size()
			id.modUnix = info.ModTime().UnixNano()
		}
	}
	return id
}

func computeAgentCacheKeyForChain(chain []ancestorProcess) string {
	return computeAgentCacheKeyForChainWithIdentity(chain, resolveAgentCacheExeIdentity())
}

func computeAgentCacheKeyForChainWithIdentity(chain []ancestorProcess, exe agentCacheExeIdentity) string {
	// Fixed primitive struct; json.Marshal cannot fail.
	material, _ := json.Marshal(struct {
		Version        int               `json:"v"`
		PayloadVersion string            `json:"pv"`
		Target         string            `json:"t"`
		UID            int               `json:"u"`
		ExeSize        int64             `json:"es"`
		ExeMod         int64             `json:"em"`
		Chain          []ancestorProcess `json:"c"`
	}{
		Version:        agentCacheFormatVersion,
		PayloadVersion: PayloadVersion,
		Target:         currentGOOS + "/" + currentGOARCH,
		UID:            os.Geteuid(),
		ExeSize:        exe.size,
		ExeMod:         exe.modUnix,
		Chain:          chain,
	})
	sum := sha256.Sum256(material)
	return hex.EncodeToString(sum[:])
}

func extractMatchedAgentPID(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var payload struct {
		Process struct {
			PID int `json:"pid"`
		} `json:"process"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Process.PID <= 0 {
		return 0
	}
	return payload.Process.PID
}

func lookupCachedAgentForChainWithIdentity(
	normChain []ancestorProcess,
	exe agentCacheExeIdentity,
	lookup func(string) (AgentSnapshot, bool),
) (snapshot AgentSnapshot, primaryKey string, hit bool) {
	if len(normChain) == 0 || lookup == nil {
		return AgentSnapshot{}, "", false
	}
	for i := 0; i < len(normChain); i++ {
		key := computeAgentCacheKeyForChainWithIdentity(normChain[i:], exe)
		if i == 0 {
			primaryKey = key
		}
		if cached, ok := lookup(key); ok {
			return cached, primaryKey, true
		}
		if i+1 >= len(normChain) || !isTransientWrapper(normChain[i].Comm) {
			break
		}
	}
	return AgentSnapshot{}, primaryKey, false
}

func resolveAgentCacheStoreKeys(
	normChain []ancestorProcess,
	primaryKey string,
	exe agentCacheExeIdentity,
	snapshot AgentSnapshot,
) []string {
	if (snapshot.State != StateReady && snapshot.State != AgentUnknown) || snapshot.ErrorCode != 0 || len(snapshot.raw) == 0 {
		return nil
	}
	if snapshot.State == StateReady && len(normChain) > 1 {
		if matchedPID := extractMatchedAgentPID(snapshot.raw); matchedPID > 0 {
			for idx := 1; idx < len(normChain); idx++ {
				if normChain[idx].PID == matchedPID {
					anchorKey := computeAgentCacheKeyForChainWithIdentity(normChain[idx:], exe)
					if primaryKey != "" && primaryKey != anchorKey {
						return []string{anchorKey, primaryKey}
					}
					return []string{anchorKey}
				}
			}
		}
	}
	if snapshot.State == AgentUnknown && len(normChain) > 1 {
		idx := 0
		for idx+1 < len(normChain) && isTransientWrapper(normChain[idx].Comm) {
			idx++
		}
		if idx > 0 {
			return []string{computeAgentCacheKeyForChainWithIdentity(normChain[idx:], exe)}
		}
	}
	if primaryKey == "" {
		return nil
	}
	return []string{primaryKey}
}

func agentCacheDisabled() bool {
	v := strings.TrimSpace(os.Getenv(disableAgentCacheEnv))
	return v != "" && v != "0" && !strings.EqualFold(v, "false")
}

func computeAgentCacheKey() (string, bool) {
	if agentCacheDisabled() {
		return "", false
	}
	chain, ok := agentCacheAncestry()
	if !ok || len(chain) == 0 {
		return "", false
	}
	return computeAgentCacheKeyForChain(normalizeAncestryForCache(chain)), true
}

func agentCacheFilePath(key string) (string, bool) {
	if key == "" {
		return "", false
	}
	cacheDir, err := userCacheDir()
	if err != nil || cacheDir == "" {
		return "", false
	}
	return filepath.Join(cacheDir, "dws", "runtime-context", "agent-cache", PayloadVersion, key+".json"), true
}

func readAgentCacheFile(path string) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		data, err := agentCacheReadFile(path)
		if err == nil || !agentCacheFileBusy(err) || attempt >= len(agentCacheRetryDelays) {
			return data, err
		}
		agentCacheSleep(agentCacheRetryDelays[attempt])
	}
}

func renameAgentCacheFile(src, dst string) error {
	for attempt := 0; ; attempt++ {
		err := agentCacheRenameFile(src, dst)
		if err == nil || !agentCacheFileBusy(err) || attempt >= len(agentCacheRetryDelays) {
			return err
		}
		agentCacheSleep(agentCacheRetryDelays[attempt])
	}
}

func writeAgentCacheTempFile(dir string, data []byte) (string, error) {
	tmpFile, err := agentCacheCreateTemp(dir, ".agent-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

func readCachedAgentEntry(key string) (path string, info os.FileInfo, record cachedAgentRecord, snapshot AgentSnapshot, ok bool) {
	path, ok = agentCacheFilePath(key)
	if !ok {
		return "", nil, cachedAgentRecord{}, AgentSnapshot{}, false
	}
	info, err := agentCacheLstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > agentCacheMaxFileBytes {
		return "", nil, cachedAgentRecord{}, AgentSnapshot{}, false
	}
	data, err := readAgentCacheFile(path)
	if err != nil {
		return "", nil, cachedAgentRecord{}, AgentSnapshot{}, false
	}
	if json.Unmarshal(data, &record) != nil {
		return "", nil, cachedAgentRecord{}, AgentSnapshot{}, false
	}
	if record.Version != agentCacheFormatVersion || record.PayloadVersion != PayloadVersion || record.Key != key || record.ErrorCode != 0 {
		return "", nil, cachedAgentRecord{}, AgentSnapshot{}, false
	}
	age := agentCacheNow().Unix() - record.CreatedAtUnix
	if age < 0 || time.Duration(age)*time.Second > agentCacheTTL {
		return "", nil, cachedAgentRecord{}, AgentSnapshot{}, false
	}
	snapshot = parseAgentResult(record.Raw, record.ErrorCode, nil)
	if snapshot.State != StateReady && snapshot.State != AgentUnknown {
		return "", nil, cachedAgentRecord{}, AgentSnapshot{}, false
	}
	return path, info, record, snapshot, true
}

func loadCachedAgentSnapshot(key string) (AgentSnapshot, bool) {
	path, info, _, snapshot, ok := readCachedAgentEntry(key)
	if !ok {
		return AgentSnapshot{}, false
	}
	now := agentCacheNow()
	if now.Sub(info.ModTime()) > agentCacheTouchInterval {
		_ = agentCacheChtimes(path, now, now)
	}
	return snapshot, true
}

func storeCachedAgentSnapshot(key string, snapshot AgentSnapshot) {
	if key == "" || (snapshot.State != StateReady && snapshot.State != AgentUnknown) || snapshot.ErrorCode != 0 || len(snapshot.raw) == 0 {
		return
	}
	path, ok := agentCacheFilePath(key)
	if !ok {
		return
	}
	now := agentCacheNow()
	if _, _, existingRecord, existingSnapshot, exists := readCachedAgentEntry(key); exists {
		age := time.Duration(now.Unix()-existingRecord.CreatedAtUnix) * time.Second
		if existingSnapshot.State == snapshot.State && existingSnapshot.AgentID == snapshot.AgentID && age < agentCacheRefreshWindow {
			return
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	data, err := json.Marshal(cachedAgentRecord{
		Version:        agentCacheFormatVersion,
		PayloadVersion: PayloadVersion,
		Key:            key,
		CreatedAtUnix:  now.Unix(),
		ErrorCode:      snapshot.ErrorCode,
		Raw:            snapshot.raw,
	})
	if err != nil || len(data) > agentCacheMaxFileBytes {
		return
	}
	tmpPath, err := writeAgentCacheTempFile(dir, data)
	if err != nil {
		return
	}
	if err := renameAgentCacheFile(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	pruneAgentCacheDir(dir, path)
}

func pruneAgentCacheDir(dir, keepPath string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	now := agentCacheNow()
	type cacheEntry struct {
		path    string
		modTime time.Time
	}
	kept := make([]cacheEntry, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		fullPath := filepath.Join(dir, name)
		info, err := agentCacheLstat(fullPath)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if fullPath != keepPath && now.Sub(info.ModTime()) > agentCacheTTL {
			_ = os.Remove(fullPath)
			continue
		}
		kept = append(kept, cacheEntry{path: fullPath, modTime: info.ModTime()})
	}
	if len(kept) <= agentCacheMaxEntries {
		return
	}
	sort.Slice(kept, func(i, j int) bool {
		return kept[i].modTime.Before(kept[j].modTime)
	})
	excess := len(kept) - agentCacheMaxEntries
	for _, item := range kept {
		if excess <= 0 {
			break
		}
		if item.path == keepPath {
			continue
		}
		_ = os.Remove(item.path)
		excess--
	}
}
