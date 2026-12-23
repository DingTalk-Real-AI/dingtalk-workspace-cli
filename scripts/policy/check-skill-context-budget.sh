#!/bin/sh
set -eu

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)"
cd "$ROOT"

python3 scripts/gen_skill_shortcut_sections.py --check

python3 scripts/policy/skill_context_budget.py

chat_skill="skills/multi/dingtalk-chat/SKILL.md"
aisearch_skill="skills/multi/dingtalk-aisearch/SKILL.md"
doc_skill="skills/multi/dingtalk-doc/SKILL.md"

shortcut_rows="$(
	awk '
		/<!-- VISIBLE_SHORTCUTS_START -->/ { in_block = 1; next }
		/<!-- VISIBLE_SHORTCUTS_END -->/ { in_block = 0 }
		in_block && /^\| `dws chat \+/ { count++ }
		END { print count + 0 }
	' "$chat_skill"
)"
if [ "$shortcut_rows" -ne 0 ]; then
	printf '%s\n' \
		"skill context budget exceeded: $chat_skill re-expanded $shortcut_rows shortcut rows" >&2
	exit 1
fi

doc_shortcut_rows="$(
	awk '
		/<!-- VISIBLE_SHORTCUTS_START -->/ { in_block = 1; next }
		/<!-- VISIBLE_SHORTCUTS_END -->/ { in_block = 0 }
		in_block && /^\| `dws doc \+/ { count++ }
		END { print count + 0 }
	' "$doc_skill"
)"
if [ "$doc_shortcut_rows" -ne 0 ]; then
	printf '%s\n' \
		"skill context budget exceeded: $doc_skill re-expanded $doc_shortcut_rows shortcut rows" >&2
	exit 1
fi

for required_heading in \
	"## 最小 DWS 执行契约" \
	"## Golden Route" \
	"## 关键结果语义" \
	"## 写生命周期" \
	"## 上下文预算" \
	"## 按需加载" \
	"## 错误最短路径"
do
	if ! grep -Fq "$required_heading" "$chat_skill"; then
		printf '%s\n' \
			"skill value regression: $chat_skill is missing $required_heading" >&2
		exit 1
	fi
done

for required_heading in \
	"## 最小 DWS 执行契约" \
	"## Golden Route" \
	"## 关键结果语义" \
	"## 按需加载" \
	"## 错误最短路径"
do
	if ! grep -Fq "$required_heading" "$doc_skill"; then
		printf '%s\n' \
			"skill value regression: $doc_skill is missing $required_heading" >&2
		exit 1
	fi
done

for required_route in \
	"+search" \
	"+fetch" \
	"+create" \
	"+update" \
	"+checkpoint-update" \
	"+export"
do
	if ! grep -Fq -- "$required_route" "$doc_skill"; then
		printf '%s\n' \
			"skill route regression: $doc_skill is missing $required_route" >&2
		exit 1
	fi
done

for heading_reference in \
	"skills/multi/dingtalk-doc/references/doc/doc-block.md" \
	"skills/multi/dingtalk-doc/references/doc/doc-update.md"
do
	if ! grep -Fq -- '--level 1' "$heading_reference" || \
		! grep -Fq 'heading.level="heading-1"' "$heading_reference"; then
		printf '%s\n' \
			"skill heading contract regression: $heading_reference must distinguish numeric CLI input from Runtime readback" >&2
		exit 1
	fi
	if grep -Fq 'heading.level=1' "$heading_reference"; then
		printf '%s\n' \
			"skill heading contract regression: $heading_reference expects the wrong Runtime projection" >&2
		exit 1
	fi
done

for forbidden_route in \
	"## 标准 SOP" \
	"doc_create_and_write.py" \
	"只在任务命中时读取一个精确 reference" \
	"MUST 先用 Read" \
	"先用 Read 工具完整读取"
do
	if grep -Fq "$forbidden_route" "$doc_skill"; then
		printf '%s\n' \
			"skill route regression: $doc_skill restored legacy route: $forbidden_route" >&2
		exit 1
	fi
done

for required_reference_rule in \
	"Golden Route 已给出命令且参数足够时，禁止读取 reference" \
	"才最多读取一个 reference" \
	"\`+create\`、\`+fetch\`、\`+update\` append/overwrite、\`+export\`、\`+import\` 禁止读取 reference"
do
	if ! grep -Fq "$required_reference_rule" "$doc_skill"; then
		printf '%s\n' \
			"skill reference budget regression: $doc_skill is missing $required_reference_rule" >&2
		exit 1
	fi
done

if grep -Fq "../dingtalk-shared/SKILL.md" "$doc_skill"; then
	printf '%s\n' \
		"skill context regression: $doc_skill requires full dingtalk-shared cold-start loading" >&2
	exit 1
fi

for required_route in \
	"+dm" \
	"+send-to-group" \
	"+messages-send" \
	"+chat-messages" \
	"+search-msg" \
	"--download-resources" \
	"+conversation-list-top"
do
	if ! grep -Fq -- "$required_route" "$chat_skill"; then
		printf '%s\n' \
			"skill route regression: $chat_skill is missing $required_route" >&2
		exit 1
	fi
done

for forbidden_route in \
	"## 标准 SOP" \
	"dws aisearch person --keyword" \
	"dws aisearch person --query" \
	"dws chat message send-by-webhook" \
	"dt_media_upload" \
	"MUST 先用 Read"
do
	if grep -Fq "$forbidden_route" "$chat_skill"; then
		printf '%s\n' \
			"skill route regression: $chat_skill restored legacy route: $forbidden_route" >&2
		exit 1
	fi
done

if grep -Fq "../dingtalk-shared/SKILL.md" "$chat_skill"; then
	printf '%s\n' \
		"skill context regression: $chat_skill requires full dingtalk-shared cold-start loading" >&2
	exit 1
fi

for bounded_skill in "$chat_skill" "$aisearch_skill"
do
	if grep -Fq '| head' "$bounded_skill"; then
		printf '%s\n' \
			"skill output budget regression: $bounded_skill recommends shell head truncation" >&2
		exit 1
	fi
done

printf '%s\n' "skill context routes: ok (shortcut_rows=$shortcut_rows doc_shortcut_rows=$doc_shortcut_rows)"
