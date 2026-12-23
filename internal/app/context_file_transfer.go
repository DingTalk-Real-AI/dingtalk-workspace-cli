// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
)

const contextUploadTimeoutGuidance = "EC 直传按文件计时，默认 30 分钟。用 --timeout 指定秒数，例如 --timeout 3600 调至 1 小时。低于 1800 秒仍按 30 分钟，最长 24 小时。"

// Only controlled local diagnostics use this type. Never wrap network errors
// or upload metadata: those can contain temporary credentials and signed URLs.
type contextUploadFailure string

func (e contextUploadFailure) Error() string { return string(e) }

// Upload credentials never enter the CLI result or an error string. The HTTP
// client has no OAuth middleware, redirects, or automatic write retries.
func newContextUploadClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport:     transport,
		Timeout:       max(30*time.Minute, helpers.FilePutClientTimeout()),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func contextSendUpload(ctx context.Context, input contextUploadInput, meta map[string]any) error {
	return contextTransferUpload(ctx, input, meta, newContextUploadClient(nil).Do)
}

func contextTransferUpload(ctx context.Context, input contextUploadInput, meta map[string]any, do func(*http.Request) (*http.Response, error)) error {
	if meta["credentialsAvailable"] != true {
		return contextUploadFailure("upload credentials unavailable")
	}
	expires, valid := contextGeneration(meta["expiresAt"])
	if !valid || int64(expires) <= time.Now().UnixMilli() {
		return contextUploadFailure("upload credentials expired or missing expiry")
	}
	target := stringMapValue(meta, "uploadUrl")
	kind := stringMapValue(meta, "uploadType")
	headers := contextUploadStringMap(meta["uploadHeaders"])
	var native map[string]any
	if kind == "STS_SIGNATURE" {
		cloud, _ := meta["cloudUploadInfo"].(map[string]any)
		native, _ = cloud["stsSignatureInfo"].(map[string]any)
		if native == nil {
			return contextUploadFailure("native upload metadata missing")
		}
		// Native OSS tickets may supply a bare authority. Always use HTTPS;
		// an explicit URL must contain only the endpoint authority.
		rawEndpoint := strings.TrimSpace(stringMapValue(native, "endPoint"))
		if !strings.Contains(rawEndpoint, "://") {
			rawEndpoint = "https://" + rawEndpoint
		}
		endpoint, err := url.Parse(rawEndpoint)
		if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil ||
			(endpoint.Path != "" && endpoint.Path != "/") || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
			return contextUploadFailure("native upload endpoint invalid")
		}
		bucket := stringMapValue(native, "bucket")
		key := stringMapValue(native, "objectKey")
		if bucket == "" || key == "" || strings.ContainsAny(bucket, "/\\:@") {
			return contextUploadFailure("native upload object invalid")
		}
		if !strings.HasPrefix(endpoint.Hostname(), bucket+".") {
			endpoint.Host = bucket + "." + endpoint.Host
		}
		endpoint.Path = "/" + key
		target = endpoint.String()
		kind = "OSS_PRESIGNED_PUT"
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return contextUploadFailure("upload endpoint invalid")
	}
	// Match the final destination, including the bucket host assembled for STS.
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host != "aliyuncs.com" && !strings.HasSuffix(host, ".aliyuncs.com") &&
		host != "dingtalk.com" && !strings.HasSuffix(host, ".dingtalk.com") {
		return contextUploadFailure("upload endpoint domain not allowed")
	}
	var body io.Reader = input.Reader
	length := input.Size
	method := http.MethodPut
	if kind == "OSS_POST" {
		method = http.MethodPost
		fields := contextUploadStringMap(meta["uploadFields"])
		if len(fields) == 0 {
			return contextUploadFailure("upload form missing")
		}
		var framing bytes.Buffer
		writer := multipart.NewWriter(&framing)
		keys := make([]string, 0, len(fields))
		for key := range fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			_ = writer.WriteField(key, fields[key]) // bytes.Buffer writes cannot fail.
		}
		_, _ = writer.CreateFormFile("file", input.Name)
		prefix := append([]byte(nil), framing.Bytes()...)
		_ = writer.Close()
		suffix := framing.Bytes()[len(prefix):]
		body = io.MultiReader(bytes.NewReader(prefix), input.Reader, bytes.NewReader(suffix))
		length += int64(len(prefix) + len(suffix))
		headers = map[string]string{"Content-Type": writer.FormDataContentType()}
	} else if kind != "OSS_PRESIGNED_PUT" {
		return contextUploadFailure("upload protocol unavailable")
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return contextUploadFailure("upload request invalid")
	}
	req.ContentLength = length
	for key, value := range headers {
		if strings.EqualFold(key, "Cookie") || strings.EqualFold(key, "Proxy-Authorization") || strings.EqualFold(key, "Host") || strings.EqualFold(key, "Content-Length") {
			return contextUploadFailure("upload header invalid")
		}
		req.Header.Set(key, value)
	}
	if native != nil {
		ak := stringMapValue(native, "accessKeyId")
		secret := stringMapValue(native, "accessKeySecret")
		token := stringMapValue(native, "accessToken")
		if ak == "" || secret == "" || token == "" {
			return contextUploadFailure("native credentials unavailable")
		}
		date := time.Now().UTC().Format(http.TimeFormat)
		req.Header.Set("Date", date)
		req.Header.Set("Content-Type", input.ContentType)
		req.Header.Set("x-oss-security-token", token)
		canonical := "PUT\n\n" + input.ContentType + "\n" + date + "\nx-oss-security-token:" + token + "\n/" + stringMapValue(native, "bucket") + "/" + stringMapValue(native, "objectKey")
		signer := hmac.New(sha1.New, []byte(secret))
		_, _ = signer.Write([]byte(canonical))
		req.Header.Set("Authorization", "OSS "+ak+":"+base64.StdEncoding.EncodeToString(signer.Sum(nil)))
	}
	response, err := do(req)
	if err != nil {
		return contextUploadFailure("upload transport result unknown")
	}
	if response == nil || response.Body == nil {
		return contextUploadFailure("upload response missing")
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return contextUploadFailure(fmt.Sprintf("upload HTTP status %d", response.StatusCode))
	}
	return nil
}

func contextUploadStringMap(raw any) map[string]string {
	result := map[string]string{}
	if values, ok := raw.(map[string]string); ok {
		return values
	}
	if values, ok := raw.(map[string]any); ok {
		for key, value := range values {
			if text, ok := value.(string); ok {
				result[key] = text
			}
		}
	}
	return result
}
