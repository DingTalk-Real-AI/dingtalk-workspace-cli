// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package edition

import (
	"reflect"
	"slices"
	"testing"
)

// 服务窗 MCP 登记在正式网关：端点必须是 mcp-gw 的 server/11126 服务路径，
// 实例由网关按登录身份解析；带上 access_key 的共享实例 URL 既会绕过组织解析，
// 也不能进入仓库。
func TestCrossPlatformCoverageServiceWindowSupplementEndpoint(t *testing.T) {
	want := ServerInfo{
		ID: "service-window", Name: "钉钉服务窗",
		Endpoint: "https://mcp-gw.dingtalk.com/server/11126",
	}
	count := 0
	for _, server := range openSupplementServers() {
		if server.ID == want.ID {
			count++
			if !reflect.DeepEqual(server, want) {
				t.Fatalf("service-window endpoint = %#v, want %#v", server, want)
			}
		}
	}
	if count != 1 {
		t.Fatalf("service-window registered %d times, want 1", count)
	}
	if slices.Contains(openVisibleProducts(), want.ID) {
		t.Fatal("service-window must use explicit helper registration")
	}
}
