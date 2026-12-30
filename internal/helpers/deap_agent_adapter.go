// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package helpers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/atomicfile"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

// 数字员工直接复用 Agent 协议注册表，不包含机器人专用的外部连接器。
func digitalEmployeeChannels() []string {
	channels := []string{"dsh"}
	for name := range agentSpecs {
		channels = append(channels, name)
	}
	sort.Strings(channels)
	return channels
}

type digitalEmployeeAdapterConfig struct {
	SelfOpenDingTalkID  string                 `json:"selfOpenDingTalkId,omitempty"`
	SelfIdentityProfile string                 `json:"selfIdentityProfile,omitempty"`
	Binding             digitalEmployeeBinding `json:"binding"`
	Options             connectAgentOptions    `json:"options"`
	AlwaysOn            bool                   `json:"alwaysOn"`
	Name                string                 `json:"name,omitempty"`
	ReplyMode           string                 `json:"replyMode,omitempty"`
	ReplyCardForward    bool                   `json:"replyCardForward,omitempty"`
}

// digitalEmployeeAdapter 接收已经完成身份准备的非敏感配置。
// DSH 交给外部宿主；local Adapter 在 DWS 内维护 Event 与 Agent。
type digitalEmployeeAdapter interface {
	Connect(*cobra.Command, digitalEmployeeAdapterConfig) error
}
type digitalEmployeeLocalAdapter struct{}
type digitalEmployeeDSHAdapter struct{}

var digitalEmployeeResolveAdapter = digitalEmployeeAdapterFor

func digitalEmployeeAdapterFor(channel string) (digitalEmployeeAdapter, error) {
	if channel == "dsh" {
		return digitalEmployeeDSHAdapter{}, nil
	}
	if _, ok := agentSpecs[channel]; ok {
		return digitalEmployeeLocalAdapter{}, nil
	}
	return nil, fmt.Errorf("unsupported digital employee adapter")
}

func (digitalEmployeeDSHAdapter) Connect(cmd *cobra.Command, cfg digitalEmployeeAdapterConfig) error {
	b := cfg.Binding
	status, err := registerEmployeeDSH(cmd.Context(), cfg)
	if err != nil {
		return err
	}
	if runtime, e := employeeDSHControl(cmd.Context(), b, "start"); e == nil && runtime.RuntimeState == "running" && runtime.TransportReady && runtime.ExecutorReady {
		return writeDWSMachineEnvelope(cmd, employeeLifecycleStatus(cmd.Context(), b))
	}
	return writeDWSMachineEnvelope(cmd, digitalEmployeeConnectResult{RuntimeBindingID: b.RuntimeBindingID, DeviceID: b.DeviceID, Status: status, AgentUUID: b.AgentUUID, Channel: "dsh", DWSProfile: b.DWSProfile, OperatorOpenDingTalkID: b.OperatorOpenDingTalkID, ProtocolVersion: 1, RestartRequired: true})
}

func registerEmployeeDSH(ctx context.Context, cfg digitalEmployeeAdapterConfig) (string, error) {
	b := cfg.Binding
	registration := map[string]any{"schemaVersion": 1, "agentUuid": b.AgentUUID, "dwsProfile": b.DWSProfile, "operatorOpenDingTalkId": b.OperatorOpenDingTalkID, "protocolVersion": 1}
	registration["bindingRevision"] = b.BindingRevision
	if cfg.Name != "" {
		registration["name"] = cfg.Name
	}
	status, err := deapConnectRegisterDSH(ctx, registration)
	if err != nil {
		return "", fmt.Errorf("数字员工 Profile 已保存为 %s，但 DSH 注册失败；请运行 dingtalk-tag connect restart --agent-uuid %s 幂等补注册并启动，无需重新换票: %w", b.DWSProfile, b.AgentUUID, err)
	}
	return status, nil
}

func digitalEmployeeScope(profile string) string {
	return "employee-" + strings.TrimSuffix(filepath.Base(digitalEmployeeBindingPath("", profile)), ".json")
}

func digitalEmployeeRuntimeDir(profile string) string {
	return filepath.Join(deapConnectConfigDir(), "digital-employees", digitalEmployeeScope(profile))
}

func bindingChannel(b digitalEmployeeBinding) string {
	if b.Channel == "" {
		return "dsh"
	}
	return b.Channel
}

func checkDigitalEmployeeBinding(dir, profile, uuid, channel string) error {
	b, err := loadDigitalEmployeeBinding(dir, profile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if employeeBindingState(b) == "unbound" {
		return nil
	}
	if b.AgentUUID != uuid || bindingChannel(b) != channel {
		return fmt.Errorf("数字员工已有 %s binding；不能覆盖不同员工或 Adapter 的绑定，请先 connect unbind，再 connect", bindingChannel(b))
	}
	return nil
}

func resolveDigitalEmployeeChannel(cmd *cobra.Command) (string, error) {
	requested := devAppStringFlag(cmd, "channel")
	if (requested == "" || requested == "auto") && devAppStringFlag(cmd, "agent-cmd") != "" {
		requested = "custom"
	}
	channel, _ := resolveConnectChannel(requested)
	for _, supported := range digitalEmployeeChannels() {
		if supported == channel {
			return channel, nil
		}
	}
	return "", fmt.Errorf("无法选择受支持的数字员工 Agent，请指定 --channel（%s）；只保存 Profile 请使用 dingtalk-tag manage login；OpenClaw/Hermes 暂未适配", strings.Join(digitalEmployeeChannels(), "|"))
}

func validateDigitalEmployeeAdapter(cmd *cobra.Command) error {
	if commandBoolFlag(cmd, "local-lease") {
		if devAppStringFlag(cmd, "channel") != "dsh" || commandBoolFlag(cmd, "local-worker") || commandBoolFlag(cmd, "local-supervise") || commandBoolFlag(cmd, "daemon") || commandDryRun(cmd) {
			return fmt.Errorf("invalid lease options")
		}
		return nil
	}
	if commandBoolFlag(cmd, "local-worker") || commandBoolFlag(cmd, "local-supervise") {
		if commandBoolFlag(cmd, "local-worker") && commandBoolFlag(cmd, "local-supervise") {
			return fmt.Errorf("invalid worker mode")
		}
		if commandBoolFlag(cmd, "daemon") || commandDryRun(cmd) {
			return fmt.Errorf("invalid internal worker options")
		}
		return nil
	}
	channel, err := resolveDigitalEmployeeChannel(cmd)
	if err != nil {
		return err
	}
	if channel == "dsh" {
		for _, name := range digitalEmployeeAdapterFlagNames() {
			if cmd.Flags().Changed(name) {
				return fmt.Errorf("DSH 由外部宿主管理，不接受 --%s", name)
			}
		}
		return nil
	}
	if commandBoolFlag(cmd, "alwayson") && !commandBoolFlag(cmd, "daemon") {
		return fmt.Errorf("--alwayson 必须与 --daemon 同时使用")
	}
	if commandBoolFlag(cmd, "daemon") && !daemonDetachEnabled {
		return fmt.Errorf("当前平台不支持 --daemon")
	}
	_, err = digitalEmployeeOptions(cmd)
	return err
}

func digitalEmployeeAdapterFlagNames() []string {
	return []string{"agent-cmd", "agent-model", "agent-workdir", "agent-memory", "agent-timeout", "agent-permission-mode", "agent-approval-mode", "yolo", "allowed-users", "allowed-groups", "reply-mode", "reply-card-forward", "daemon", "alwayson", "local-worker", "local-supervise"}
}

func digitalEmployeeOptions(cmd *cobra.Command) (connectAgentOptions, error) {
	// 共用 dev connect 的模型/目录/权限解析；未挂载的机器人选项保持零值。
	channel, _ := resolveDigitalEmployeeChannel(cmd)
	var (
		opts connectAgentOptions
		err  error
	)
	if channel == "codex" {
		opts, err = connectAgentOptionsFromCommandForChannel(cmd, channel)
	} else {
		opts, err = connectOptionsForChannel(cmd, channel)
	}
	if err != nil {
		return opts, err
	}
	opts.Command = devAppStringFlag(cmd, "agent-cmd")
	if opts.Command == "" {
		opts.Command = strings.TrimSpace(os.Getenv("DWS_AGENT_CMD"))
	}
	if channel == "codex" {
		// 只记住显式模式；旧的 Yolo 布尔默认值不能等价为用户选择完全访问。
		mode := ""
		for _, value := range []string{devAppStringFlag(cmd, "agent-permission-mode"), os.Getenv("DWS_AGENT_PERMISSION_MODE"), devAppStringFlag(cmd, "agent-approval-mode"), os.Getenv("DWS_AGENT_APPROVAL_MODE")} {
			if strings.TrimSpace(value) != "" {
				mode = value
				break
			}
		}
		switch strings.ToLower(strings.TrimSpace(mode)) {
		case "ask":
			opts.CodexInitialPermissionMode = "ask"
		case "auto-review", "auto_review":
			opts.CodexInitialPermissionMode = "auto-review"
		case "bypass", "yolo":
			opts.CodexInitialPermissionMode = "bypass"
		default:
			if commandBoolFlag(cmd, "yolo") {
				opts.CodexInitialPermissionMode = "bypass"
			}
		}
	}
	if channel == "custom" && opts.Command == "" {
		return opts, fmt.Errorf("custom 需要 --agent-cmd")
	}
	if channel != "custom" && opts.Command != "" {
		return opts, fmt.Errorf("自定义命令请使用 --channel custom")
	}
	if opts.Timeout < 0 {
		return opts, fmt.Errorf("agent-timeout 不能为负数")
	}
	if opts.WorkDir != "" {
		opts.WorkDir, err = employeeAbsPath(opts.WorkDir)
		if err != nil {
			return opts, err
		}
		info, e := os.Stat(opts.WorkDir)
		if e != nil || !info.IsDir() {
			return opts, fmt.Errorf("agent-workdir 必须是存在的目录")
		}
	}
	if channel != "orca" {
		opts.OrcaAgent, opts.OrcaBot, opts.OrcaTerminal = "", "", ""
	}
	// 不继承机器人白名单环境变量：staffId 与员工开放 ID 不可混用。
	opts.AllowedUsers = splitCommaList(devAppStringFlag(cmd, "allowed-users"))
	opts.AllowedGroups = splitCommaList(devAppStringFlag(cmd, "allowed-groups"))
	opts.ReplyCard = false
	return opts, nil
}

func digitalEmployeeAgentFlags() []LeafFlag {
	return []LeafFlag{
		{Name: "reply-mode", Default: "a2ui", Enum: []string{"a2ui", "text"}, Usage: "DWS 直接托管本地 Agent 的回复模式：a2ui 发送占位并更新最终答案，已适配的 Agent 同时显示公开进度，未适配公开进度的 Agent 仍用文本；text 仅发送最终文本。外部宿主接入（--channel dsh）不接受此参数"},
		{Name: "reply-card-forward", Kind: LeafBool, Default: "false", Usage: "允许转发新创建的 A2UI 回复卡片，默认关闭；仅对 A2UI 回复生效，不修改已发送卡片"},
		{Name: "local-lease", Kind: LeafBool, Hidden: true, Usage: "internal: DSH 员工占用凭据无关的本地运行锁"},
		{Name: "binding-revision", Hidden: true, Usage: "internal: 精确绑定版本"},
		{Name: "runtime-instance-id", Hidden: true, Usage: "internal: DSH 宿主运行实例"},
		{Name: "agent-cmd", Usage: "custom 命令；问题作为末参，stdout 作为回复"},
		{Name: "agent-model", Usage: "Agent 模型；同 dev connect"},
		{Name: "agent-workdir", Usage: "Agent 工作目录；同 dev connect"},
		{Name: "agent-memory", Kind: LeafBool, Default: "true", Usage: "按员工和会话保留 Agent 上下文"},
		{Name: "agent-timeout", Kind: LeafInt, Usage: "Agent 每轮超时秒数；0 不限制 Agent 回合，Codex 桌面共享仍受连接和结果等待上限约束"},
		{Name: "agent-permission-mode", Enum: []string{"ask", "auto-review", "bypass"}, Usage: "Agent 权限模式；Codex 仅初始化新会话，未传或 auto-review 为帮我批准，已有会话跟随 Codex 人工设置；其他 Agent 同 dev connect"},
		{Name: "agent-approval-mode", Enum: []string{"ask", "auto-review", "yolo"}, Usage: "Agent 审批模式；Codex 另支持 auto-review，其他同 dev connect"},
		{Name: "yolo", Kind: LeafBool, Usage: "显式选择 Agent 最高权限模式"},
		{Name: "allowed-users", Usage: "其他本地场景的额外 userId 白名单；local_agent 使用 DEAP 已发布可见范围"},
		{Name: "allowed-groups", Usage: "其他本地场景的群白名单；local_agent 按 DEAP 已发布范围校验发送者"},
		{Name: "daemon", Kind: LeafBool, Usage: "在后台启动 Event 和 Agent（Windows 不支持）"},
		{Name: "alwayson", Kind: LeafBool, Usage: "配合 --daemon 在允许的重试预算内恢复 worker"},
		{Name: "local-worker", Kind: LeafBool, Hidden: true, Usage: "internal: 从员工 Profile 的已保存配置运行"},
		{Name: "local-supervise", Kind: LeafBool, Hidden: true, Usage: "internal: 监督员工 worker"},
	}
}

func prepareDigitalEmployeeLocal(cmd *cobra.Command, binding digitalEmployeeBinding, accessToken string) (connectAgentOptions, error) {
	opts, err := digitalEmployeeOptions(cmd)
	if err != nil {
		return opts, err
	}
	users := []string{binding.OperatorOpenDingTalkID}
	for _, uid := range opts.AllowedUsers {
		id, e := resolveExactOperatorOpenDingTalkID(cmd.Context(), accessToken, uid)
		if e != nil {
			return opts, fmt.Errorf("allowed-users 无法精确解析: %w", e)
		}
		users = append(users, id)
	}
	opts.AllowedUsers = users
	return opts, nil
}

func (digitalEmployeeLocalAdapter) Connect(cmd *cobra.Command, cfg digitalEmployeeAdapterConfig) error {
	binding := cfg.Binding
	dir := digitalEmployeeRuntimeDir(binding.DWSProfile)
	if s, _ := readDigitalEmployeeState(dir); employeeStateAlive(s) {
		return fmt.Errorf("数字员工连接已运行，请先停止后修改配置")
	}
	// 只有显式 connect 完成新一轮主管授权后开始新预算；worker/restart 不重置。
	if err := writeEmployeeJSON(filepath.Join(dir, "retry.json"), employeeRetryState{}); err != nil {
		return err
	}
	if commandBoolFlag(cmd, "daemon") {
		return startDigitalEmployeeDaemon(cmd, cfg)
	}
	return runDigitalEmployeeForeground(cmd, cfg)
}

func employeeStateAlive(s digitalEmployeeRunState) bool {
	return (s.SupervisorPID > 0 && processAlive(s.SupervisorPID)) || (s.PID > 0 && processAlive(s.PID))
}

func writeEmployeeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return atomicfile.WriteWithOps(path, 0600, atomicfile.Ops{
		MkdirAll: atomicMkdirAll, CreateTemp: atomicCreateTemp,
		Remove: atomicRemove, Rename: renameEmployeeSnapshot,
	}, func(file atomicfile.TempFile) error {
		_, err := file.Write(data)
		return err
	})
}

func loadDigitalEmployeeConfig(profile string) (digitalEmployeeAdapterConfig, error) {
	var cfg digitalEmployeeAdapterConfig
	data, err := os.ReadFile(filepath.Join(digitalEmployeeRuntimeDir(profile), "adapter.json"))
	if err != nil {
		return cfg, err
	}
	if err = json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("invalid adapter configuration")
	}
	// 旧连接未显式选择模式时随升级启用卡片；显式 text 保持不变。
	if cfg.ReplyMode == "" {
		cfg.ReplyMode = "a2ui"
	}
	if cfg.ReplyMode != "a2ui" && cfg.ReplyMode != "text" {
		return cfg, fmt.Errorf("invalid adapter reply mode")
	}
	if bindingChannel(cfg.Binding) == "codex" {
		cfg.Options.CodexInitialPermissionMode, err = employeeCodexInitialMode(cfg.Options)
		if err != nil {
			return cfg, err
		}
	}
	if !validMachineString(cfg.SelfOpenDingTalkID) {
		return cfg, fmt.Errorf("adapter 缺少自身开放 ID，请重新 connect 初始化，不能跳过自消息过滤")
	}
	b, err := loadDigitalEmployeeBinding(deapConnectConfigDir(), profile)
	if err != nil || !sameEmployeeBinding(b, cfg.Binding) || b.DWSProfile != profile || bindingChannel(b) == "dsh" || employeeBindingState(b) != "bound" || employeeDesiredState(b) != "running" {
		return cfg, fmt.Errorf("adapter configuration does not match employee binding")
	}
	if err := checkEmployeeServerOperation(b); err != nil {
		return cfg, err
	}
	// 运行策略只以权威绑定为准，旧 adapter 快照不覆盖最新绑定。
	cfg.Binding = b
	return cfg, nil
}

func digitalEmployeeResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{Outcomes: []contract.ResultOutcome{"success"}, DataSchema: json.RawMessage(`{"type":"object","properties":{"deviceId":{"type":"string","description":"稳定设备标识"},"runtimeBindingId":{"type":"string","description":"最后确认的服务端绑定 ID；解绑后保留历史 ID"},"serverBindingState":{"type":"string","description":"本地服务端回执状态，不代表在线；bound/unbound/unregistered/unknown/commit_pending"},"status":{"type":"string","description":"连接状态"},"agentUuid":{"type":"string","description":"数字员工 ID"},"channel":{"type":"string","description":"Adapter 类型"},"dwsProfile":{"type":"string","description":"员工精确 Profile"},"pid":{"type":"integer","description":"本地运行进程"},"logPath":{"type":"string","description":"无正文运行日志"},"restartRequired":{"type":"boolean","description":"是否需要外部宿主重启"},"items":{"type":"array","description":"连接列表","items":{"type":"object"}},"bindingState":{"type":"string","description":"本机绑定状态"},"desiredState":{"type":"string","description":"期望运行状态"},"runtimeState":{"type":"string","description":"实际运行状态或 unknown"},"bindingRevision":{"type":"integer","description":"绑定版本"},"runtimeInstanceId":{"type":"string","description":"运行实例标识"},"sourceState":{"type":"string","description":"事件上游连接状态；未知来源不推断为已连接"},"transportReady":{"type":"boolean","description":"已观测的事件传输就绪，不代表业务消息送达"},"executorReady":{"type":"boolean","description":"Agent 初始化就绪"},"observedAt":{"type":"string","description":"状态观察时间"},"operationId":{"type":"string","description":"解绑或换绑操作 ID"},"reasonCode":{"type":"string","description":"稳定阻塞原因"},"nextAction":{"type":"string","description":"安全恢复建议"}}}`)}
}

func digitalEmployeeCapabilitiesResultSpec() *contract.ResultSpec {
	return &contract.ResultSpec{Outcomes: []contract.ResultOutcome{"success"}, DataSchema: json.RawMessage(`{"type":"object","properties":{"schemaVersion":{"type":"integer","description":"输入 Schema 版本"},"protocolVersion":{"type":"integer","description":"机器协议版本"},"channel":{"type":"string","description":"Adapter 类型"},"auditMode":{"type":"string","description":"审计要求"},"capabilities":{"type":"object","description":"支持的协议操作","properties":{"eventConsume":{"type":"boolean","description":"支持 Event Consumer"},"replyStdin":{"type":"boolean","description":"兼容 stdin 引用回复"},"operatorPrivateStdin":{"type":"boolean","description":"兼容 stdin 固定主管私聊"},"chatDelivery":{"type":"boolean","description":"通用 chat 支持 stdin、员工上下文和统一发送回执"},"bindingAccessPolicy":{"type":"boolean","description":"绑定查询始终返回 platform 或 local_allowlist 访问策略；入站不再查询远端可见范围"}}}}}`)}
}

func newDigitalEmployeeStatusCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		PostMount: deapAgentNoArgs,
		Use:       "status", Short: "数字员工连接 status", Flags: []LeafFlag{{Name: "agent-uuid", Usage: "本地已绑定的数字员工 ID", Required: true}},
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        contract.SafetySpec{Effect: "read", Risk: "medium", Confirmation: "not_required", Idempotency: "idempotent"},
		RunE:          func(cmd *cobra.Command, _ []string) error { return runDigitalEmployeeLifecycle(cmd, "status") },
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: dingtalkTagProductID, Name: "connect_status", CanonicalPath: "dingtalk-tag.connect_status", CLIPath: "dingtalk-tag connect status", PrimaryCLIPath: "dingtalk-tag connect status", Group: "connect"},
			Description: "管理已绑定数字员工的本地进程；DSH 通过本机宿主执行员工级控制；不重新获取主管授权码。",
			Result:      digitalEmployeeResultSpec(),
			Interface:   &contract.InterfaceSpec{Mode: "local", Availability: "available", Reason: "读取本地绑定并管理所属进程"},
			Parameters:  []contract.ParamDecl{{Name: "agent-uuid", Property: "agentUuid"}},
			Selection:   contract.SelectionSpec{AgentSummary: "数字员工本地连接 status", UseWhen: []string{"需要对数字员工连接执行 status"}, AvoidWhen: []string{"机器人连接管理使用 dev connect；创建员工使用 manage"}, Examples: []string{"dws dingtalk-tag connect status --agent-uuid <agentUuid>"}},
		},
	})
}

func newDigitalEmployeeListCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		PostMount: deapAgentNoArgs,
		Use:       "list", Short: "数字员工连接 list", Flags: nil,
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        contract.SafetySpec{Effect: "read", Risk: "medium", Confirmation: "not_required", Idempotency: "idempotent"},
		RunE:          func(cmd *cobra.Command, _ []string) error { return runDigitalEmployeeLifecycle(cmd, "list") },
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: dingtalkTagProductID, Name: "connect_list", CanonicalPath: "dingtalk-tag.connect_list", CLIPath: "dingtalk-tag connect list", PrimaryCLIPath: "dingtalk-tag connect list", Group: "connect"},
			Description: "管理已绑定数字员工的本地进程；DSH 通过本机宿主执行员工级控制；不重新获取主管授权码。",
			Result:      digitalEmployeeResultSpec(),
			Interface:   &contract.InterfaceSpec{Mode: "local", Availability: "available", Reason: "读取本地绑定并管理所属进程"},
			Parameters:  nil,
			Selection:   contract.SelectionSpec{AgentSummary: "数字员工本地连接 list", UseWhen: []string{"需要对数字员工连接执行 list"}, AvoidWhen: []string{"机器人连接管理使用 dev connect；创建员工使用 manage"}, Examples: []string{"dws dingtalk-tag connect list"}},
		},
	})
}

func newDigitalEmployeeStopCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		PostMount: deapAgentNoArgs,
		Use:       "stop", Short: "数字员工连接 stop", Flags: []LeafFlag{{Name: "agent-uuid", Usage: "本地已绑定的数字员工 ID", Required: true}},
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "not_required", Idempotency: "idempotent"},
		RunE:          func(cmd *cobra.Command, _ []string) error { return runDigitalEmployeeLifecycle(cmd, "stop") },
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: dingtalkTagProductID, Name: "connect_stop", CanonicalPath: "dingtalk-tag.connect_stop", CLIPath: "dingtalk-tag connect stop", PrimaryCLIPath: "dingtalk-tag connect stop", Group: "connect"},
			DryRun:      deapAgentPlanDryRun,
			Description: "管理已绑定数字员工的本地进程；DSH 通过本机宿主执行员工级控制；不重新获取主管授权码。",
			Result:      digitalEmployeeResultSpec(),
			Interface:   &contract.InterfaceSpec{Mode: "local", Availability: "available", Reason: "读取本地绑定并管理所属进程"},
			Parameters:  []contract.ParamDecl{{Name: "agent-uuid", Property: "agentUuid"}},
			Selection:   contract.SelectionSpec{AgentSummary: "数字员工本地连接 stop", UseWhen: []string{"需要对数字员工连接执行 stop"}, AvoidWhen: []string{"机器人连接管理使用 dev connect；创建员工使用 manage"}, Examples: []string{"dws dingtalk-tag connect stop --agent-uuid <agentUuid>"}},
		},
	})
}

func newDigitalEmployeeRestartCommand() *cobra.Command {
	return NewLeafCommand(LeafSpec{
		PostMount: deapAgentNoArgs,
		Use:       "restart", Short: "数字员工连接 restart", Flags: []LeafFlag{{Name: "agent-uuid", Usage: "本地已绑定的数字员工 ID", Required: true}},
		OutputRollout: output.RolloutUnifiedActive,
		Safety:        contract.SafetySpec{Effect: "write", Risk: "medium", Confirmation: "not_required", Idempotency: "idempotent"},
		RunE:          func(cmd *cobra.Command, _ []string) error { return runDigitalEmployeeLifecycle(cmd, "restart") },
		Contract: LeafContract{
			Identity:    contract.ToolIdentitySpec{ProductID: dingtalkTagProductID, Name: "connect_restart", CanonicalPath: "dingtalk-tag.connect_restart", CLIPath: "dingtalk-tag connect restart", PrimaryCLIPath: "dingtalk-tag connect restart", Group: "connect"},
			DryRun:      deapAgentPlanDryRun,
			Description: "管理已绑定数字员工的本地进程；DSH 通过本机宿主执行员工级控制；不重新获取主管授权码。",
			Result:      digitalEmployeeResultSpec(),
			Interface:   &contract.InterfaceSpec{Mode: "local", Availability: "available", Reason: "读取本地绑定并管理所属进程"},
			Parameters:  []contract.ParamDecl{{Name: "agent-uuid", Property: "agentUuid"}},
			Selection:   contract.SelectionSpec{AgentSummary: "数字员工本地连接 restart", UseWhen: []string{"需要对数字员工连接执行 restart"}, AvoidWhen: []string{"机器人连接管理使用 dev connect；创建员工使用 manage"}, Examples: []string{"dws dingtalk-tag connect restart --agent-uuid <agentUuid>"}},
		},
	})
}

const codexEmployeeDeveloperInstructions = "你是通过钉钉协作的本地数字员工，请用简洁、自然的中文回答。根据用户明确请求和授权，使用已安装的本地技能、CLI 和工作目录中的资料完成任务；执行前读取相关技能说明，遵守其业务确认要求及当前沙箱权限。不要在没有请求时主动读写文件或执行命令；权限不足或需要交互审批时说明限制，不得声称已执行、绕过权限或输出凭据。"

// 保留此接口参数中的 context，所有运行操作必须服从宿主取消。
var digitalEmployeeNewForwarder = func(ctx context.Context, cfg digitalEmployeeAdapterConfig) (forwarder, error) {
	if bindingChannel(cfg.Binding) == "codex" {
		mode, err := employeeCodexInitialMode(cfg.Options)
		if err != nil {
			return nil, err
		}
		cfg.Options.CodexInitialPermissionMode = mode
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg.Options.PrivateDiagnostics = true
	fwd, err := newLocalAgentForwarder(cfg.Binding.Channel, digitalEmployeeScope(cfg.Binding.DWSProfile)+"-"+cfg.Binding.Channel, cfg.Options)
	if codex, ok := fwd.(*codexAppServerForwarder); ok {
		// 数字员工可按用户授权执行本地任务；群聊机器人保留原有问答限制。
		codex.developerInstructions = codexEmployeeDeveloperInstructions
		codex.initialPermissionMode = cfg.Options.CodexInitialPermissionMode
	}
	return fwd, err
}

// 旧配置只用 Yolo=false 保存显式 ask；缺少新字段不能被解释为自动审核。
// 只改变新建会话的初始值，已有 thread 继续恢复其最新人工权限。
func employeeCodexInitialMode(opts connectAgentOptions) (string, error) {
	switch opts.CodexInitialPermissionMode {
	case "":
		if !opts.Yolo {
			return "legacy-ask", nil
		}
	case "ask", "auto-review", "bypass", "legacy-ask":
	default:
		return "", fmt.Errorf("invalid saved Codex permission mode")
	}
	return opts.CodexInitialPermissionMode, nil
}

var digitalEmployeeReadyTimeout = 45 * time.Second
