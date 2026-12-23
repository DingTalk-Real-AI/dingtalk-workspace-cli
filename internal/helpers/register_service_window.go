// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

// service-window（钉钉服务窗）沿用公开产品的手写注册路径（同 voip/sport），
// 不修改生成式 register_products.go。根命令作为公开顶层产品出现在
// dws --help 的 Discovered MCP Services；MCP 端点由 edition 的 supplement
// servers 提供，本期 16 个工具叶子全部由 helpers 声明（article 创作类
// draft/preview/publish 因正文素材上传能力未就绪暂不注册，恢复时取消注释即可）。
func init() {
	RegisterPublicNamed("service-window", func() Handler {
		return wukongHandler{name: "service-window", buildFn: newServiceWindowCommand}
	})
}
