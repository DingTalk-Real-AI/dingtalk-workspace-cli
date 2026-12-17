// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package personal

import (
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
)

func buildMailRuleParam(opts RuleOptions) (string, map[string]any, error) {
	address := strings.TrimSpace(opts.Email)
	emailUID := strings.TrimSpace(opts.EmailUID)
	switch {
	case address != "" && emailUID == "":
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Address != address {
			return "", nil, errors.New("--email requires a single mailbox address")
		}
		return "all", map[string]any{"email": address}, nil
	case emailUID != "" && address == "":
		return "all", map[string]any{"emailUid": emailUID}, nil
	default:
		return "", nil, errors.New("user_mail_message_created requires exactly one of --email or --email-uid")
	}
}

type MailEventOutput struct {
	Type        string `json:"type"`
	EventID     string `json:"event_id"`
	Timestamp   int64  `json:"timestamp" format:"timestamp_ms"`
	SubscribeID string `json:"subscribe_id"`
	BizID       string `json:"biz_id" description:"按接收用户区分的投递去重键"`
	EventTime   int64  `json:"event_time" format:"timestamp_ms"`
	Email       string `json:"email" description:"实际收件地址"`
	EmailUID    string `json:"email_uid" description:"邮箱账号 UID，主地址和别名共用"`
	MessageID   string `json:"message_id" description:"邮箱内稳定邮件 ID（stableMimeId）"`
}

func projectMailEvent(base baseEventOutput, raw json.RawMessage) (any, error) {
	var payload struct {
		BizID     string `json:"bizid"`
		EventTime int64  `json:"event_time"`
		Body      struct {
			Email     string `json:"email"`
			EmailUID  string `json:"emailUid"`
			MessageID string `json:"messageId"`
		} `json:"body"`
	}
	if err := decodeRequiredPayload(raw, &payload); err != nil {
		return base, err
	}
	body := payload.Body
	if payload.EventTime <= 0 || payload.BizID == "" ||
		body.EmailUID == "" || body.Email == "" || body.MessageID == "" {
		return base, errors.New("new mail event requires bizid, event_time, email, emailUid and messageId")
	}
	return MailEventOutput{
		Type:        base.Type,
		EventID:     base.EventID,
		Timestamp:   base.Timestamp,
		SubscribeID: base.SubscribeID,
		BizID:       payload.BizID,
		EventTime:   payload.EventTime,
		Email:       body.Email,
		EmailUID:    body.EmailUID,
		MessageID:   body.MessageID,
	}, nil
}
