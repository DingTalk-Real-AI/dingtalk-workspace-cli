// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build darwin

package keychain

import (
	"context"
	"os"
	"sync"
	"time"
)

const (
	darwinReadDEKOperation = "read DEK from macOS Keychain"
	darwinSystemDEKTTL     = 30 * time.Second
)

type darwinSystemDEKCacheKey struct {
	service    string
	storageDir string
}

type darwinSystemDEKEntry struct {
	key        []byte
	generation uint64
	expiresAt  time.Time
}

type darwinSystemDEKInflight struct {
	resetEpoch uint64
	generation uint64
	done       chan struct{}
	key        []byte
	err        error
}

type darwinSystemDEKCache struct {
	mu          sync.Mutex
	resetEpoch  uint64
	generations map[darwinSystemDEKCacheKey]uint64
	entries     map[darwinSystemDEKCacheKey]darwinSystemDEKEntry
	inflight    map[darwinSystemDEKCacheKey]*darwinSystemDEKInflight
}

var (
	darwinSystemDEKs = newDarwinSystemDEKCache()
	dekCacheNow      = time.Now
)

// InvalidateDEKCache discards the cached DEK and detaches older lookups for
// this storage directory. The next read rechecks Keychain without creating a key.
func InvalidateDEKCache(service string) {
	if os.Getenv(DisableKeychainEnv) == "" {
		darwinSystemDEKs.invalidate(service)
	}
}

func newDarwinSystemDEKCache() *darwinSystemDEKCache {
	return &darwinSystemDEKCache{
		generations: make(map[darwinSystemDEKCacheKey]uint64),
		entries:     make(map[darwinSystemDEKCacheKey]darwinSystemDEKEntry),
		inflight:    make(map[darwinSystemDEKCacheKey]*darwinSystemDEKInflight),
	}
}

func makeDarwinSystemDEKCacheKey(service string) darwinSystemDEKCacheKey {
	return darwinSystemDEKCacheKey{
		service:    service,
		storageDir: StorageDir(service),
	}
}

func cloneDEKBytes(src []byte) []byte {
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}

func zeroDEKBytes(b []byte) {
	clear(b)
}

func (c *darwinSystemDEKCache) get(service string, runtime darwinKeychainRuntime) ([]byte, uint64, bool, error) {
	key, gen, canRefresh, err, _ := c.getWithDone(service, runtime)
	return key, gen, canRefresh, err
}

func (c *darwinSystemDEKCache) getWithDone(service string, runtime darwinKeychainRuntime) ([]byte, uint64, bool, error, <-chan struct{}) {
	cacheKey := makeDarwinSystemDEKCacheKey(service)

	c.mu.Lock()
	if entry, ok := c.entries[cacheKey]; ok {
		if dekCacheNow().Before(entry.expiresAt) {
			cloned := cloneDEKBytes(entry.key)
			c.mu.Unlock()
			return cloned, entry.generation, true, nil, finishedDarwinKeychainWorker()
		}
		zeroDEKBytes(entry.key)
		delete(c.entries, cacheKey)
	}

	flight, waiting := c.inflight[cacheKey]
	if !waiting {
		c.generations[cacheKey]++
		flight = &darwinSystemDEKInflight{
			resetEpoch: c.resetEpoch,
			generation: c.generations[cacheKey],
			done:       make(chan struct{}),
		}
		c.inflight[cacheKey] = flight
		c.mu.Unlock()

		worker := startDarwinKeychainWorker(darwinReadDEKOperation, func() darwinKeychainResult {
			if err := runtime.checkAvailable(); err != nil {
				return darwinKeychainResult{err: err}
			}
			key, err := readStoredSystemDEK(service, runtime)
			return darwinKeychainResult{key: key, err: err}
		})
		go c.completeInflight(cacheKey, flight, worker)
	} else {
		c.mu.Unlock()
	}

	ctx, cancel := context.WithTimeout(context.Background(), runtime.timeout)
	defer cancel()

	select {
	case <-flight.done:
		if flight.err != nil {
			return nil, 0, false, flight.err, flight.done
		}
		// A follower may have joined a lookup that sampled the key before rotation.
		return cloneDEKBytes(flight.key), flight.generation, waiting, nil, flight.done
	case <-ctx.Done():
		c.detachTimedOutInflight(cacheKey, flight)
		return nil, 0, false, NewUnavailableError(darwinReadDEKOperation, ctx.Err()), flight.done
	}
}

func (c *darwinSystemDEKCache) completeInflight(cacheKey darwinSystemDEKCacheKey, flight *darwinSystemDEKInflight, worker darwinKeychainWorker) {
	res := <-worker.result
	<-worker.done

	c.mu.Lock()
	if c.resetEpoch == flight.resetEpoch {
		if c.inflight[cacheKey] == flight {
			delete(c.inflight, cacheKey)
		}
		if res.err == nil && len(res.key) == dekBytes && c.generations[cacheKey] == flight.generation {
			c.storeLocked(cacheKey, flight.generation, res.key)
		}
	}
	if res.err == nil && len(res.key) == dekBytes {
		flight.key = cloneDEKBytes(res.key)
	}
	flight.err = res.err
	close(flight.done)
	c.mu.Unlock()
}

func (c *darwinSystemDEKCache) detachTimedOutInflight(cacheKey darwinSystemDEKCacheKey, flight *darwinSystemDEKInflight) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resetEpoch == flight.resetEpoch && c.inflight[cacheKey] == flight {
		delete(c.inflight, cacheKey)
		c.generations[cacheKey]++
	}
}

func (c *darwinSystemDEKCache) invalidateGeneration(service string, generation uint64) {
	cacheKey := makeDarwinSystemDEKCacheKey(service)
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry, ok := c.entries[cacheKey]; ok && entry.generation == generation {
		zeroDEKBytes(entry.key)
		delete(c.entries, cacheKey)
	}
	if c.generations[cacheKey] == generation {
		c.generations[cacheKey]++
		delete(c.inflight, cacheKey)
	}
}

func (c *darwinSystemDEKCache) invalidate(service string) (uint64, uint64) {
	cacheKey := makeDarwinSystemDEKCacheKey(service)
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry, ok := c.entries[cacheKey]; ok {
		zeroDEKBytes(entry.key)
		delete(c.entries, cacheKey)
	}
	delete(c.inflight, cacheKey)
	c.generations[cacheKey]++
	return c.resetEpoch, c.generations[cacheKey]
}

func (c *darwinSystemDEKCache) storeIfGeneration(service string, resetEpoch, generation uint64, key []byte) {
	cacheKey := makeDarwinSystemDEKCacheKey(service)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resetEpoch == resetEpoch && c.generations[cacheKey] == generation && len(key) == dekBytes {
		c.storeLocked(cacheKey, generation, key)
	}
}

func (c *darwinSystemDEKCache) storeLocked(cacheKey darwinSystemDEKCacheKey, generation uint64, key []byte) {
	c.entries[cacheKey] = darwinSystemDEKEntry{
		key:        cloneDEKBytes(key),
		generation: generation,
		expiresAt:  dekCacheNow().Add(darwinSystemDEKTTL),
	}
}

func (c *darwinSystemDEKCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.entries {
		zeroDEKBytes(entry.key)
	}
	c.resetEpoch++
	c.generations = make(map[darwinSystemDEKCacheKey]uint64)
	c.entries = make(map[darwinSystemDEKCacheKey]darwinSystemDEKEntry)
	c.inflight = make(map[darwinSystemDEKCacheKey]*darwinSystemDEKInflight)
}

func resetSystemDEKCache() {
	darwinSystemDEKs.reset()
}
