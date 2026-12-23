// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

// conference 沿用公开产品的手写注册路径，不修改生成式 register_products.go。
// MCP 端点由 edition 的 conference 补充服务提供。
func init() {
	RegisterPublicNamed("conference", func() Handler {
		return wukongHandler{name: "conference", buildFn: newConferenceCommand}
	})
}
