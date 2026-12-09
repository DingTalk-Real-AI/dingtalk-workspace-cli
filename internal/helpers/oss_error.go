package helpers

import (
	"encoding/xml"
	"strings"
)

// ossErrorDetail 是 OSS 错误响应 XML（<Error> 根节点）的可读字段。
type ossErrorDetail struct {
	XMLName   xml.Name `xml:"Error"`
	Code      string   `xml:"Code"`
	Message   string   `xml:"Message"`
	RequestID string   `xml:"RequestId"`
	HostID    string   `xml:"HostId"`
	EC        string   `xml:"EC"`
}

// parseOSSError 解析 OSS 错误响应体；非 OSS XML（JSON、纯文本等）返回 nil，
// 由调用方保持原始 body 输出。
func parseOSSError(body string) *ossErrorDetail {
	trimmed := strings.TrimSpace(body)
	if !strings.HasPrefix(trimmed, "<?xml") && !strings.HasPrefix(trimmed, "<Error") {
		return nil
	}
	var detail ossErrorDetail
	if err := xml.Unmarshal([]byte(trimmed), &detail); err != nil {
		return nil
	}
	if detail.Code == "" && detail.Message == "" && detail.RequestID == "" {
		return nil
	}
	return &detail
}

func (d *ossErrorDetail) summary() string {
	parts := make([]string, 0, 5)
	if d.Code != "" {
		parts = append(parts, "Code: "+d.Code)
	}
	if d.Message != "" {
		parts = append(parts, "Message: "+d.Message)
	}
	if d.RequestID != "" {
		parts = append(parts, "RequestId: "+d.RequestID)
	}
	if d.EC != "" {
		parts = append(parts, "EC: "+d.EC)
	}
	if d.HostID != "" {
		parts = append(parts, "HostId: "+d.HostID)
	}
	return strings.Join(parts, ", ")
}

// ossAccessDeniedHint 对 OSS 403 AccessDenied 给出归因与上报指引（上传/下载共用）。
// 文案按 decorateUploadSizeError 先例内联中文，不新增 locale 词条。
const ossAccessDeniedHint = "提示: OSS 访问被拒绝（AccessDenied），通常为服务端签发的临时访问凭证缺少对应 OSS 授权或受权限策略限制，请携带错误信息中的 RequestId 与 EC 联系服务端排查凭证授权"
