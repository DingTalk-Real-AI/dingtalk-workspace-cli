package helpers

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

const ossAccessDeniedXML = `<?xml version="1.0" encoding="UTF-8"?>
<Error>
  <Code>AccessDenied</Code>
  <Message>You have no right to access this object because of bucket acl.</Message>
  <RequestId>65F000000000000000000001</RequestId>
  <HostId>example-bucket.storage.example</HostId>
  <EC>0003-00000001</EC>
</Error>`

func TestCrossPlatformCoverageParseOSSError(t *testing.T) {
	detail := parseOSSError(ossAccessDeniedXML)
	if detail == nil {
		t.Fatal("OSS 错误 XML 应解析成功")
	}
	if detail.Code != "AccessDenied" || detail.RequestID != "65F000000000000000000001" || detail.EC != "0003-00000001" {
		t.Errorf("字段解析不符: %+v", detail)
	}
	if detail.Message == "" || detail.HostID == "" {
		t.Errorf("Message/HostId 应解析: %+v", detail)
	}

	// 无 XML 声明、直接 <Error> 根节点也应解析
	bare := parseOSSError("<Error><Code>NoSuchKey</Code><Message>not found</Message></Error>")
	if bare == nil || bare.Code != "NoSuchKey" {
		t.Errorf("裸 <Error> 根节点应解析: %+v", bare)
	}

	for name, body := range map[string]string{
		"空 body":    "",
		"纯文本":       "denied",
		"JSON":      `{"code":"Forbidden","message":"no permission"}`,
		"非 Error 根": "<Other><Code>AccessDenied</Code></Other>",
		"截断 XML":    "<Error><Code>AccessDenied</Code>",
		"字段全空":      "<Error></Error>",
	} {
		if got := parseOSSError(body); got != nil {
			t.Errorf("%s 不应识别为 OSS 错误: %+v", name, got)
		}
	}
}

func TestCrossPlatformCoverageOSSErrorSummary(t *testing.T) {
	full := parseOSSError(ossAccessDeniedXML).summary()
	for _, want := range []string{"Code: AccessDenied", "Message: ", "RequestId: 65F000000000000000000001", "EC: 0003-00000001", "HostId: example-bucket.storage.example"} {
		if !strings.Contains(full, want) {
			t.Errorf("summary 缺少 %q: %s", want, full)
		}
	}
	minimal := (&ossErrorDetail{Code: "NoSuchKey"}).summary()
	if minimal != "Code: NoSuchKey" {
		t.Errorf("缺失字段不应输出: %s", minimal)
	}
}

func TestCrossPlatformCoverageHTTPStatusErrorRendering(t *testing.T) {
	// OSS 403 AccessDenied → 可读字段 + 归因提示，保留 HTTP 403 前缀
	err := &httpStatusError{StatusCode: 403, Body: ossAccessDeniedXML}
	msg := err.Error()
	if !strings.HasPrefix(msg, "HTTP 403: ") {
		t.Errorf("必须保留 HTTP %%d 前缀: %s", msg)
	}
	for _, want := range []string{"Code: AccessDenied", "RequestId: 65F000000000000000000001", "EC: 0003-00000001", "提示", "服务端"} {
		if !strings.Contains(msg, want) {
			t.Errorf("403 渲染缺少 %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "<?xml") {
		t.Errorf("解析成功后不应再输出原始 XML: %s", msg)
	}

	// OSS 403 非 AccessDenied（如签名不匹配）→ 只解析，不加凭证归因提示
	sig := &httpStatusError{StatusCode: 403, Body: "<Error><Code>SignatureDoesNotMatch</Code><Message>sig</Message></Error>"}
	if strings.Contains(sig.Error(), "提示") {
		t.Errorf("非 AccessDenied 不应加凭证归因提示: %s", sig.Error())
	}

	// OSS 非 403 → 只解析，不加提示
	notFound := &httpStatusError{StatusCode: 404, Body: "<Error><Code>NoSuchKey</Code><Message>not found</Message></Error>"}
	if !strings.Contains(notFound.Error(), "Code: NoSuchKey") || strings.Contains(notFound.Error(), "提示") {
		t.Errorf("404 应仅解析: %s", notFound.Error())
	}

	// 非 XML body → 输出与既有格式完全一致
	plain := &httpStatusError{StatusCode: 403, Body: "denied"}
	if plain.Error() != "HTTP 403: denied" {
		t.Errorf("非 XML body 渲染不应变化: %s", plain.Error())
	}
	empty := &httpStatusError{StatusCode: 500}
	if empty.Error() != "HTTP 500: " {
		t.Errorf("空 body 渲染不应变化: %s", empty.Error())
	}
}

func TestCrossPlatformCoverageOSSErrorTypedSemantics(t *testing.T) {
	base := &httpStatusError{StatusCode: 403, Body: ossAccessDeniedXML}
	wrapped := fmt.Errorf("OSS upload failed: %w", base)

	// errors.As 与字段语义不变
	var se *httpStatusError
	if !errors.As(wrapped, &se) || se.StatusCode != 403 || se.Body != ossAccessDeniedXML {
		t.Fatalf("typed 语义被破坏: %v", wrapped)
	}
	// isAuthStatusError：typed 与文本兜底（HTTP 403 子串）均命中
	if !isAuthStatusError(wrapped) {
		t.Error("包装后的 OSS 403 应命中 isAuthStatusError")
	}
	if !isAuthStatusError(fmt.Errorf("plain: %s", base.Error())) {
		t.Error("文本形态 HTTP 403 兜底应命中")
	}
	// 413 体积装饰不受渲染影响
	sizeErr := decorateUploadSizeError(&httpStatusError{StatusCode: 413, Body: "too large"}, "")
	if !strings.Contains(sizeErr.Error(), "提示") {
		t.Errorf("413 装饰应保留: %v", sizeErr)
	}
	// OSS XML body 的 403 不触发体积装饰
	if got := decorateUploadSizeError(base, uploadTypeCenterToken); got != error(base) {
		t.Errorf("403 不应触发体积装饰: %v", got)
	}
}
