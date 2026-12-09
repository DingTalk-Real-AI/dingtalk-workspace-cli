// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/auth"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/spf13/cobra"
)

// Filesystem boundaries shared by employee lifecycle operations. Tests inject
// failures here instead of depending on Unix permissions or filesystem races.
var employeeReadFile = os.ReadFile
var employeeStat = os.Stat
var employeeReadDir = os.ReadDir
var employeeOpenFile = os.OpenFile
var employeeMarshalJSON = json.Marshal
var employeeMarshalIndent = json.MarshalIndent
var employeeAbsPath = filepath.Abs

// digitalEmployeeBindingPath 使用 Profile 摘要隔离多员工配置；文件内容仍保留
// 精确 Profile 用于读回校验，但不保存任何 Token 或授权码。
func digitalEmployeeBindingPath(configDir, profile string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(profile)))
	return filepath.Join(configDir, "digital-employees", fmt.Sprintf("%x.json", digest[:]))
}

func employeeBindingLockPath(profile string) string {
	return filepath.Join(deapConnectConfigDir(), "digital-employees", digitalEmployeeScope(profile), "binding-lock")
}

func saveDigitalEmployeeBinding(configDir string, binding digitalEmployeeBinding) error {
	lock, err := auth.AcquireDualLock(context.Background(), filepath.Join(configDir, "digital-employees", digitalEmployeeScope(binding.DWSProfile), "binding-lock"))
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := checkDigitalEmployeeBinding(configDir, binding.DWSProfile, binding.AgentUUID, bindingChannel(binding)); err != nil {
		return err
	}
	if binding.SchemaVersion != 1 || !validMachineString(binding.AgentUUID) || !validMachineString(binding.DWSProfile) ||
		!validMachineString(binding.OperatorOpenDingTalkID) ||
		(binding.RuntimeBindingID != "" && !validMachineString(binding.RuntimeBindingID)) {
		return fmt.Errorf("invalid digital employee binding")
	}
	data, err := employeeMarshalIndent(binding, "", "  ")
	if err != nil {
		return fmt.Errorf("encode digital employee binding: %w", err)
	}
	return AtomicWriteJSON(digitalEmployeeBindingPath(configDir, binding.DWSProfile), append(data, '\n'))
}

func validateEmployeeMachineBinding(cmd *cobra.Command, agentUUID string) error {
	profile := employeeCommandProfile(cmd)
	if profile == "" {
		return fmt.Errorf("channel requires an explicit digital employee --profile")
	}
	b, err := employeeCommandBinding(cmd)
	if err != nil && execctx.IsServerMode(CommandContext(cmd)) {
		return err
	}
	if err != nil || b.DWSProfile != profile || b.AgentUUID != agentUUID || bindingChannel(b) != devAppStringFlag(cmd, "channel") {
		return fmt.Errorf("channel does not match digital employee binding")
	}
	return nil
}

func loadDigitalEmployeeBinding(configDir, profile string) (digitalEmployeeBinding, error) {
	var binding digitalEmployeeBinding
	data, err := employeeReadFile(digitalEmployeeBindingPath(configDir, profile))
	if err != nil {
		return binding, err
	}
	return decodeDigitalEmployeeBinding(data, profile)
}

func decodeDigitalEmployeeBinding(data []byte, profile string) (digitalEmployeeBinding, error) {
	var binding digitalEmployeeBinding
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&binding); err != nil {
		return digitalEmployeeBinding{}, fmt.Errorf("invalid digital employee binding")
	}
	if binding.SchemaVersion != 1 || binding.DWSProfile != strings.TrimSpace(profile) || !validMachineString(binding.AgentUUID) ||
		!validMachineString(binding.OperatorOpenDingTalkID) ||
		(binding.RuntimeBindingID != "" && !validMachineString(binding.RuntimeBindingID)) {
		return digitalEmployeeBinding{}, fmt.Errorf("invalid digital employee binding")
	}
	return binding, nil
}

// Only non-secret employee binding metadata lives in the request filesystem.
// Credentials always remain the explicit AuthContext; no profile token fallback.
func employeeCommandProfile(cmd *cobra.Command) string {
	if execctx.IsServerMode(CommandContext(cmd)) {
		return strings.TrimSpace(devAppStringFlag(cmd, "profile"))
	}
	return strings.TrimSpace(auth.RuntimeProfile())
}
func employeeCommandBinding(cmd *cobra.Command) (digitalEmployeeBinding, error) {
	ctx := CommandContext(cmd)
	profile := employeeCommandProfile(cmd)
	if !execctx.IsServerMode(ctx) {
		return deapChannelLoadBinding(deapConnectConfigDir(), profile)
	}
	if profile == "" {
		return digitalEmployeeBinding{}, fmt.Errorf("channel requires an explicit digital employee --profile")
	}
	data, err := execctx.ReadFile(ctx, digitalEmployeeBindingPath(".dws", profile))
	if err != nil {
		return digitalEmployeeBinding{}, err
	}
	return decodeDigitalEmployeeBinding(data, profile)
}
func employeeMetadataPath(profile, name string) string {
	return filepath.Join(".dws", "digital-employees", digitalEmployeeScope(profile), name)
}
