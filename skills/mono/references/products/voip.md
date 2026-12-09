# VoIP 通话纪要自动开启

命令入口：`dws voip minutes auto-start`。长尾能力，不在 `dws --help` 展示但可直接执行；调用加 `--format json`，参数或确认语义不确定时读一次 `dws schema "voip minutes auto-start" --compact`。

## 选择与准备

- 用户要求“开启/关闭通话纪要自动开启、通话自动纪要开关”时使用；只覆盖当前登录用户的个人 1v1 音视频通话，目标用户由服务端按登录态注入，不传 uid，也不支持替他人设置。
- 发起通话走 [AI 语音外呼](outbound-call.md)，监听来电走 `dws event consume user_voip_call_receive_invite`，读取纪要内容走 `dws minutes`；本命令不发起通话、不返回纪要。

## 执行规则

- `--enable` 必填布尔：开启传 `--enable`，关闭必须显式 `--enable=false`（只写 flag 名等价 true）。
- 写操作 `confirmation=user_required`：先 `--dry-run` 预览并向用户确认目标状态，确认后才加 `--yes`。
- 只有服务端返回 `success=true` 才算设置成功；`remote_outcome_unknown` 时核实实际通话行为，不自动重试。
- 无查询工具，不要循环回读本命令；行为验证引导用户发起一通 VoIP 通话或走听记产品查询。

深度说明见 [multi VoIP 参考](../../../multi/dingtalk-misc/references/voip.md)。