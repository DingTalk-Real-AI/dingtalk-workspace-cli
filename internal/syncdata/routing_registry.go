// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package syncdata

import (
	"fmt"
	"strings"
	"sync"
)

var (
	cmdToProductMu         sync.RWMutex
	registeredCmdToProduct = map[string]string{}
)

// RegisterCmdToProduct registers a CLI command to product ID mapping merged
// into CmdToProduct(). Panics if command or product is empty/has surrounding
// whitespace, or if command is already mapped to a different product.
func RegisterCmdToProduct(command, product string) {
	if command == "" || strings.TrimSpace(command) != command {
		panic(fmt.Sprintf("syncdata: invalid command name %q", command))
	}
	if product == "" || strings.TrimSpace(product) != product {
		panic(fmt.Sprintf("syncdata: invalid product ID %q for command %q", product, command))
	}
	cmdToProductMu.Lock()
	defer cmdToProductMu.Unlock()
	if existing, ok := baseCmdToProduct()[command]; ok && existing != product {
		panic(fmt.Sprintf("syncdata: conflicting command-to-product mapping for %q: existing %q, got %q", command, existing, product))
	}
	if existing, ok := registeredCmdToProduct[command]; ok && existing != product {
		panic(fmt.Sprintf("syncdata: conflicting command-to-product mapping for %q: existing %q, got %q", command, existing, product))
	}
	registeredCmdToProduct[command] = product
}

func mergeRegisteredCmdToProduct(base map[string]string) map[string]string {
	cmdToProductMu.RLock()
	defer cmdToProductMu.RUnlock()
	for command, product := range registeredCmdToProduct {
		base[command] = product
	}
	return base
}
