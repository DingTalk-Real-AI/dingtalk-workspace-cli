修复 Context 上传 `.md` / `.markdown` 文件时依赖系统 MIME 表的问题。
统一使用后端要求的 `text/markdown`，避免支持的文件被拒绝为 `FILE_UNSUPPORTED_FORMAT`；包含大小写扩展名及 TXT/PDF 回归测试。

支持原生 OSS 上传票据中的无协议端点，强制使用 HTTPS 并拒绝含用户信息、路径、查询或片段的端点。上传失败保留可安全展示的本地诊断，不输出凭据或底层网络错误。
