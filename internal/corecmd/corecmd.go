// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package corecmd is the shared, dispatch-agnostic base for building commands.
// It concentrates typed group policy, flag registration, the alias/env/default
// effective value fallback chain, required validation, cross-flag constraint
// declaration checks + runtime enforcement, SafetySpec-driven confirmation,
// toolArgs assembly, and Agent Runtime Schema projection.
//
// Declaration vs execution (framework rule):
//
//   - Declare = Spec data fields (Flags, Constraints, Safety,
//     ConstParams, Use/Short/Long/Example). New registers, validates,
//     confirms, and embeds those facts into dws.schema.*.
//   - Execute = Validate / Invoke / Orchestrate / RunE / PostMount. Hooks
//     consume assembled args; they must not invent the CLI surface.
//   - Annotate = explicit cobra annotations when a fact is not (yet) a Contract
//     field (e.g. a cross-flag constraint or parameter metadata fact).
//     Inference-only Schema/help is forbidden.
//   - Selection / product routing prose is declared on ContractDecl /
//     ProductDecl (delivered as contract_final). schema_hints/ is retired.
//     Identity is collected from ContractFinal.Identity on the live leaves.
//     Interface / dry-run reviewed sources must not create CLI flags.
//
// Full ToolSpec field authority: RFC §5.0.4 / homology §1.4.
//
// It is deliberately dispatch-agnostic: it never calls an MCP tool. LeafSpec
// (internal/helpers) and Shortcut (internal/shortcut) wrap these primitives and
// supply dispatch. Invoke / Orchestrate / Ctx are the #830 transitional
// dispatch API still used in production; the RFC target is mcpbind + Handler
// (do not treat removal of Invoke/Orchestrate as already landed).
//
// Behavioral contract: flag registration, value fallback, required/constraint
// semantics, confirmation behavior, and schema projection stay shared across
// Leaf and Shortcut. Evidence is split: check-generated-drift proves build-time
// projection; runtime pipeline order is covered by this package's tests plus
// leaf/risk/constraint unit tests.
package corecmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/runtimeannotate"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/wait"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/cmdutil"
)

// FlagKind is the value type of a flag.
type FlagKind int

const (
	// KindString is a string flag (default).
	KindString FlagKind = iota
	// KindInt is an integer flag (registered as cobra Int); it enters toolArgs
	// only when the value is non-zero, matching the handwritten "putInt only
	// when non-zero" semantics (e.g. devapp app-group-id).
	KindInt
	// KindBool is a boolean flag (registered as cobra Bool); it enters toolArgs
	// only when the user explicitly provided it (Changed), matching the
	// handwritten "transmit on Changed, explicit false is still sent" semantics.
	// Booleans do not participate in the alias/env fallback chain.
	KindBool
	// KindStringSlice is a string-list flag (registered as cobra StringSlice);
	// it enters toolArgs only when a non-empty element exists, elements are
	// always TrimSpace'd and empties dropped.
	KindStringSlice
)

// FlagValidationMode selects runtime validation semantics for a flag.
//
// The zero value keeps LeafSpec's fallback-aware effective-value semantics.
// ValidationShortcut preserves Shortcut's declaration-order checks: Required
// means the user must explicitly provide the flag token (even with a default),
// followed immediately by that flag's Enum validation.
type FlagValidationMode string

// ValidationShortcut is the declaration-order explicit-token mode described on
// FlagValidationMode.
const ValidationShortcut FlagValidationMode = "shortcut"

// FlagSpec declares how a flag is registered and bound into MCP toolArgs. Its
// fields intentionally mirror the former helpers.LeafFlag one-for-one so that
// helpers can alias to it without touching any call site.
type FlagSpec struct {
	Name      string   // flag name (kebab-case)
	Shorthand string   // optional one-character Cobra shorthand
	Usage     string   // registration usage text
	Kind      FlagKind // value type, defaults to KindString
	Default   string   // registration default for every Kind; also the fallback-chain tail when aliases/env are empty
	Hidden    bool     // hide the real flag from help/Schema while keeping it invocable

	// Required, when true, validates a non-empty effective value in RunE. Plain
	// Required flags aggregate into a cmdutil.ValidateRequiredFlags-compatible
	// error; when EnvVar is configured the env var is a fallback and, still
	// empty, RequiredHint (or a default hint) is reported.
	Required       bool
	ValidationMode FlagValidationMode
	RequiredError  string // exact missing-token error for ValidationShortcut
	RequiredHint   string
	// MarkRequired, when true, calls cobra MarkFlagRequired (the hard floor for
	// the catalog required projection); cobra errors before RunE. It cannot be
	// combined with Aliases (RegisterFlags panics on that declaration).
	MarkRequired bool

	Aliases []string // hidden aliases, registered with the main flag's Kind; used in order when the main flag is not explicitly provided
	EnvVar  string   // environment variable consulted when the effective value is empty (an integer flag's env value must be parseable)
	// ArgDefault covers the case where the registration default is empty but
	// toolArgs still needs a fallback. For KindString it is used when the
	// effective value is empty. For KindInt it is also the floor: when the
	// resolved integer is < 1, ArgDefault is emitted instead (cursor page-size
	// semantics). For KindBool it is emitted only when no declared flag name
	// was provided; explicit true/false still wins, and presence constraints
	// continue to count only Changed rather than this payload default.
	ArgDefault string
	// Bind is the toolArgs key; empty uses Name.
	Bind string
	// Transform converts a string effective value into the arg value; nil sends
	// it as-is. Returning (nil, nil) skips the key (for "nullable numeric: skip
	// on empty or parse failure" semantics).
	Transform        func(raw string) (any, error)
	TransformContext func(context.Context, string) (any, error)
	// OmitEmpty, when true, drops an empty effective value from toolArgs (KindInt
	// is always "non-zero only" and ignores this field).
	OmitEmpty bool
	// Trim, when true, TrimSpace's the effective value (main flag/alias/env
	// alike) and makes a whitespace-only value count as empty in required checks.
	Trim bool

	// Input declares extra input sources for a KindString flag beyond the
	// literal command-line value: InputFile enables @path (value replaced by
	// the file content), InputStdin enables - (value replaced by stdin).
	// "@@value" always escapes to the literal "@value". Only explicit CLI
	// tokens are resolved; EnvVar fallback and registration defaults pass
	// through unchanged. Resolution runs before required/enum/constraint/
	// Validate checks, so they see the payload content. Empty = flag value only.
	Input []string

	// Schema parameter final facts (embedded to dws.schema.*; assembly pass-through).
	Enum              []string // accepted values
	Format            string   // machine-readable format (e.g. uri)
	Example           string   // representative CLI value
	RequiredWhen      string   // conditional required expression (descriptive)
	SchemaDescription string   // Schema description; empty uses Usage
}

// ConstraintKind is the type of a cross-flag relationship constraint. Values
// match the shortcut framework's ConstraintKind verbatim.
type ConstraintKind string

const (
	// AtLeastOne requires at least one of Flags to be provided.
	AtLeastOne ConstraintKind = "at_least_one"
	// ExactlyOne requires exactly one of Flags to be provided.
	ExactlyOne ConstraintKind = "exactly_one"
	// MutuallyExclusive allows at most one of Flags.
	MutuallyExclusive ConstraintKind = "mutually_exclusive"
	// Custom documents validation implemented by Spec.Validate. command
	// validates the declaration and renders its help, but does not infer the
	// command-specific runtime rule.
	Custom ConstraintKind = "custom"
)

// Constraint declares a relationship over a group of flags. It is enforced
// after required validation and before the framework's Validate hook;
// "provided" reuses the effective-value fallback chain (explicit main flag →
// alias → env), so passing a compatible alias counts as provided — a capability
// the shortcut framework's bare Changed check lacks. The constraint is also
// projected into the Agent Runtime Schema (mutually_exclusive / require_one_of)
// and rendered into the --help "参数约束" section.
type Constraint struct {
	Kind  ConstraintKind
	Flags []string
	// PresenceOnly counts explicitly supplied flags, including empty strings
	// used to clear values in a partial update. Defaults remain unchanged.
	PresenceOnly bool
	// Description, when non-empty, replaces the constraint's default help text.
	Description string
}

// PositionalSpec declares one positional argument (declaration surface). The
// framework validates arity and value, binds the parsed value into toolArgs,
// and annotates the Runtime Schema positional (name/type/description/required).
type PositionalSpec struct {
	// Name is the Runtime Schema positional name (e.g. "app_id").
	Name string
	// Usage is the --help / Runtime Schema description.
	Usage string
	// Kind restricts the value type: empty/KindString keeps the raw string,
	// KindInt requires a positive integer and binds int64.
	Kind FlagKind
	// Required rejects an empty effective value (after Trim).
	Required bool
	// Trim Space-trims the raw token before checks and binding.
	Trim bool
	// Bind is the toolArgs key; empty falls back to Name.
	Bind string
}

// positionalBindKey is the toolArgs key for a positional.
func positionalBindKey(p PositionalSpec) string {
	if p.Bind != "" {
		return p.Bind
	}
	return p.Name
}

// validatePositionalDecls rejects malformed positional declarations at build
// time: unknown kinds, empty names, and bind-key collisions with flags or
// ConstParams are programming errors.
func validatePositionalDecls(spec Spec) {
	if len(spec.Positionals) == 0 {
		return
	}
	taken := map[string]bool{}
	for _, flag := range spec.Flags {
		taken[bindKey(flag)] = true
	}
	for key := range spec.ConstParams {
		taken[key] = true
	}
	optionalSeen := false
	for _, p := range spec.Positionals {
		if strings.TrimSpace(p.Name) == "" {
			panic(fmt.Sprintf("command %q declares a positional with an empty Name", spec.Use))
		}
		switch p.Kind {
		case KindString, KindInt:
		default:
			panic(fmt.Sprintf("command %q positional %q: only KindString/KindInt are supported", spec.Use, p.Name))
		}
		// 可选位置参数只允许出现在尾部：省略参数时 Cobra 按 RangeArgs 校验，
		// 前置可选会让必填/可选边界无法从 arity 推断。
		if p.Required && optionalSeen {
			panic(fmt.Sprintf("command %q positional %q: required positional cannot follow an optional one (only trailing positionals may be optional)", spec.Use, p.Name))
		}
		if !p.Required {
			optionalSeen = true
		}
		key := positionalBindKey(p)
		if taken[key] {
			panic(fmt.Sprintf("command %q positional %q bind key %q conflicts with a flag/ConstParams key", spec.Use, p.Name, key))
		}
		taken[key] = true
	}
}

// buildPositionalArgs validates and binds positional tokens into toolArgs.
// KindInt requires a positive integer (>= 1) and binds int64 so large IDs keep
// their JSON representation; Required string positionals reject empty values.
// An optional positional explicitly passed as an empty token (after Trim) is
// treated the same as omitted and stays unbound: omission is keyed on the
// effective empty value, not on the argument count.
func buildPositionalArgs(args []string, positionals []PositionalSpec) (map[string]any, error) {
	if len(positionals) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(positionals))
	for i, p := range positionals {
		// 省略尾部可选位置参数时按空值走必填/跳过逻辑（调用方用
		// RangeArgs 保证 args 长度落在 [必填数, 声明数] 区间）。
		raw := ""
		if i < len(args) {
			raw = args[i]
		}
		if p.Trim {
			raw = strings.TrimSpace(raw)
		}
		switch p.Kind {
		case KindInt:
			if raw == "" && !p.Required {
				continue
			}
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 1 {
				return nil, apperrors.NewValidation(fmt.Sprintf("参数 %s 必须是正整数", p.Name))
			}
			out[positionalBindKey(p)] = v
		default:
			if p.Required && raw == "" {
				return nil, apperrors.NewValidation(fmt.Sprintf("缺少必填参数 %s", p.Name))
			}
			if raw == "" {
				continue
			}
			out[positionalBindKey(p)] = raw
		}
	}
	return out, nil
}

// ParameterProjectionMode selects how declared flags are embedded into Runtime
// Schema annotations. The zero value makes the declaration the final parameter
// authority (the LeafSpec/command default).
type ParameterProjectionMode string

const (
	// ProjectCobraParameters preserves Cobra usage/type/default provenance and
	// annotates only facts Cobra cannot express: Required and Enum. Shortcut
	// uses this mode to converge its runtime without rewriting Catalog facts.
	ProjectCobraParameters ParameterProjectionMode = "cobra"
)

// Spec is the single typed definition of a leaf command, shared by the
// LeafSpec and (via FromShortcut) Shortcut frameworks.
//
// Declaration surface is the final Schema data source for managed leaves:
//
//	Flags (+ parameter Schema fields), Constraints, Safety, ConstParams,
//	Use/Short/Long/Example, Contract (ToolSpec groups)
//
// Schema assembly pass-throughs embedded dws.schema.* — no reviewed/hints
// parallel authority for declared fields. Safety uses contract.SafetySpec
// directly: confirmation drives the runtime gate, while effect/risk/idempotency
// are published unchanged. No safety field is inferred from another.
//
// Execution surface (hooks — not declaration):
//
//   - RunE — full escape hatch: the framework only registers flags/constraints/
//     help and hands control over.
//   - Invoke — #830 transitional single-step dispatch: runs after required/
//     constraint/Validate checks, args assembly and the Safety confirmation
//     gate, receiving the assembled toolArgs. Target: mcpbind Bind.
//   - Orchestrate — #830 transitional multi-step dispatch: same checks and
//     confirmation, receives only the Ctx. Target: Handler / orchestration.
//   - Validate / PostMount — orchestration only; must not register business flags
//     or assemble business params that belong in Flags/ConstParams.
//
// Exactly one of RunE / Invoke / ResultInvoke / Orchestrate must be set; New
// validates this at construction time. Non-leaf commands are declared
// separately through ApplyGroupPolicy so leaf execution fields can never be
// configured and then silently ignored. corecmd stays dispatch-agnostic and
// never calls a backend: the adapters (FromLeafSpec / FromShortcut) supply the
// body.
type Spec struct {
	Use           string
	Short         string
	Long          string
	Example       string
	Hidden        bool
	OutputRollout output.RolloutState

	Flags       []FlagSpec
	Constraints []Constraint
	// Positionals declares positional arguments. When non-empty the command's
	// Args validator becomes cobra.RangeArgs(required, len(Positionals)) so
	// trailing optional positionals may be omitted; values are validated and
	// bound once in the declared preflight and reused as toolArgs before the
	// Safety confirmation gate. The Runtime Schema positional is annotated
	// from the declaration.
	Positionals []PositionalSpec
	// ParameterProjection controls whether parameter facts are final
	// declaration annotations or Cobra-backed compatibility facts.
	ParameterProjection ParameterProjectionMode
	// Safety is the command's single safety source. The same contract.SafetySpec
	// is used for runtime confirmation and the published Schema. A completely
	// empty value keeps the historical read-only default; a non-empty value
	// must declare effect/risk/confirmation/idempotency together.
	Safety contract.SafetySpec
	// ConfirmFirst runs the Safety confirmation before required/constraint/
	// Validate checks instead of after them. Use it where the legacy semantics
	// were guard-first (a write without --yes fails fast with
	// confirmation_required regardless of parameter completeness). The default
	// preserves the shortcut order (checks first, confirmation just before the
	// backend call).
	ConfirmFirst bool
	// ConstParams are fixed toolArgs merged after flag assembly (e.g. precheckOnly).
	// They are payload declaration, not user flags, never satisfy Required, and
	// require an Invoke or ResultInvoke dispatcher that consumes assembled args.
	ConstParams map[string]any
	// Contract is the authoring-time leaf contract declaration (selection /
	// interface / parameters / dry-run / identity). When non-empty, embed
	// converts it once to ContractFinal for Catalog pass-through.
	Contract ContractDecl

	// Validate is the cross-flag validation hook, run after required/constraint
	// checks and before args assembly; nil skips it. Not a declaration surface.
	Validate func(cmd *cobra.Command, args []string) error
	// PostMount adjusts the built command after flag registration and before
	// RunE is set (Args/DisableAutoGenTag/annotate/…); always runs. Business
	// flags belong in Flags, not here.
	PostMount func(cmd *cobra.Command)
	// RunE fully replaces the generated body (escape hatch).
	RunE func(cmd *cobra.Command, args []string) error
	// Invoke executes a single-step command with the assembled toolArgs.
	Invoke func(c *Ctx, toolArgs map[string]any) error
	// ResultInvoke executes once and returns an immutable framework 2.0 result.
	ResultInvoke func(c *Ctx, toolArgs map[string]any) (output.CommandResult, error)
	// Orchestrate executes a multi-step command; it assembles whatever payloads
	// it needs from the Ctx.
	Orchestrate func(c *Ctx) error
	// WaitPoll executes one poll of the declared Contract.Wait capability.
	// Exactly one poll is one call; cadence, status extraction, and outcome
	// mapping belong to the framework wait phase. Required for poll/auto
	// declarations — a declared capability without a runtime implementation
	// can never honor --wait, so New rejects the pairing at construction.
	// ctx is the wait-phase deadline (--wait-timeout); leaf I/O must honor
	// it so a blocked poll cannot outlive the declared timeout.
	WaitPoll func(ctx context.Context, c *Ctx) (wait.PollDoc, error)
	// WaitEvents opens the push subscription of the declared Contract.Wait
	// capability (event/auto modes). The framework owns correlation and
	// status mapping; the leaf owns the transport. Auto mode falls back to
	// WaitPoll when the stream ends before a terminal status. ctx is the
	// same wait-phase deadline as WaitPoll; subscription setup must honor
	// it so --wait-timeout can cancel a blocked subscribe.
	WaitEvents func(ctx context.Context, c *Ctx) (wait.EventStream, error)
}

// Ctx is the framework-neutral execution context handed to Invoke/Orchestrate.
// It deliberately knows nothing about MCP or any other backend: it exposes the
// command, its positional args, and typed flag access that reuses the declared
// alias → env → default fallback chain, so a consumer reading a flag through Ctx
// gets exactly the value the required/constraint checks saw.
type Ctx struct {
	cmd   *cobra.Command
	args  []string
	flags map[string]FlagSpec
}

// newCtx builds the execution context for one command invocation.
func newCtx(cmd *cobra.Command, args []string, flags []FlagSpec) *Ctx {
	byName := make(map[string]FlagSpec, len(flags))
	for _, flag := range flags {
		byName[flag.Name] = flag
	}
	return &Ctx{cmd: cmd, args: args, flags: byName}
}

// Command returns the running cobra command.
func (c *Ctx) Command() *cobra.Command { return c.cmd }

// Args returns the positional arguments.
func (c *Ctx) Args() []string { return c.args }

// Str returns a flag's effective string value (explicit → alias → env →
// default). An undeclared name yields "".
func (c *Ctx) Str(name string) string {
	flag, ok := c.flags[name]
	if !ok {
		return ""
	}
	return EffectiveValue(c.cmd, flag)
}

// Int returns a flag's effective integer value; an unparseable or undeclared
// value yields 0 (BuildArgs reports the precise parse error for Invoke specs).
func (c *Ctx) Int(name string) int {
	flag, ok := c.flags[name]
	if !ok {
		return 0
	}
	v, err := integerValue(c.cmd, flag)
	if err != nil {
		return 0
	}
	return int(v)
}

// Bool returns a boolean flag's value.
func (c *Ctx) Bool(name string) bool {
	v, _ := c.cmd.Flags().GetBool(name)
	return v
}

// StrSlice returns a list flag's effective elements (trimmed, empties dropped).
func (c *Ctx) StrSlice(name string) []string {
	flag, ok := c.flags[name]
	if !ok {
		return nil
	}
	return sliceValue(c.cmd, flag)
}

// Changed reports whether the user explicitly passed the flag.
func (c *Ctx) Changed(name string) bool { return c.cmd.Flags().Changed(name) }

// DryRun reports the effective global --dry-run.
func (c *Ctx) DryRun() bool { return BoolFlag(c.cmd, "dry-run") }

// Wait reports the effective --wait flag. It is false on commands that did
// not declare the capability: the flag is not registered there, so passing it
// is an unknown-flag error rather than a silently ignored value.
func (c *Ctx) Wait() bool { return BoolFlag(c.cmd, waitFlagName) }

// WaitTimeoutSecs reports the effective --wait-timeout in seconds (flag
// value, then the declared default, then the framework default).
func (c *Ctx) WaitTimeoutSecs() int { return waitTimeoutSecs(c.cmd) }

// Yes reports the effective global --yes.
func (c *Ctx) Yes() bool { return BoolFlag(c.cmd, "yes") }

// NewCommand builds a cobra command from a Spec. It is the single
// orchestration path: dispatch declaration check → flag registration →
// constraint declaration checks → Runtime Schema projection → constraint help →
// PostMount → generated RunE{ [ConfirmFirst: ConfirmSafety →]
// required → constraints → Validate → BuildArgs → ConfirmSafety →
// Invoke/Orchestrate }.
//
// Behavior matches the former helpers.NewLeafCommand, which always dispatched
// (Call → Server → callMCPTool) and therefore could not express a dispatcher-less
// spec. Here that is a programming error caught at construction time, so a
// malformed spec can never run the pipeline — write-confirmation prompt
// included — and then silently exit 0 having done nothing.
func New(spec Spec) *cobra.Command {
	spec.ConstParams = cloneConstParams(spec.ConstParams)
	validateDispatchDecl(spec)
	validateConstParamsDecl(spec)
	validateSafetySpec(spec)
	validateContractDecl(spec)
	validatePositionalDecls(spec)
	normalizeWaitDecl(&spec)
	validateWaitDecl(spec)
	validateInputSpecs(spec.Use, spec.Flags)
	// Help prose inherits the declaration when not authored separately:
	// Selection.Examples (already contract-validated against the real flags)
	// double as the --help Example block, keeping one authored source.
	example := spec.Example
	if strings.TrimSpace(example) == "" && len(spec.Contract.Selection.Examples) > 0 {
		example = "  " + strings.Join(spec.Contract.Selection.Examples, "\n  ")
	}
	cmd := &cobra.Command{
		Use:     spec.Use,
		Short:   spec.Short,
		Long:    spec.Long,
		Example: example,
		Hidden:  spec.Hidden,
	}
	RegisterFlags(cmd, spec.Flags)
	registerWaitFlags(cmd, spec)
	ValidateConstraintDecls(spec.Use, spec.Flags, spec.Constraints)
	if len(spec.Positionals) > 0 {
		requiredPositionals := 0
		for _, p := range spec.Positionals {
			if p.Required {
				requiredPositionals++
			}
		}
		// 声明了可选（尾部）位置参数时必须允许省略：arity 校验取
		// [必填数, 声明数] 区间，与 Schema 发布的 required 语义一致。
		cmd.Args = cobra.RangeArgs(requiredPositionals, len(spec.Positionals))
		annos := make([]contract.RuntimeSchemaPositional, 0, len(spec.Positionals))
		for i, p := range spec.Positionals {
			positionalType := "string"
			if p.Kind == KindInt {
				positionalType = "integer"
			}
			annos = append(annos, contract.RuntimeSchemaPositional{
				Name: p.Name, Type: positionalType, Description: p.Usage,
				Required: p.Required, Index: i,
			})
		}
		runtimeannotate.AnnotateRuntimePositionals(cmd, annos...)
	}
	embedContractIntoSchema(cmd, spec)
	AnnotateConstraints(cmd, spec.Constraints)
	if help := ConstraintHelp(spec.Constraints); help != "" {
		cmd.Long = strings.TrimRight(cmd.Long, "\n") + help
	}
	if spec.PostMount != nil {
		spec.PostMount(cmd)
	}
	attachInterfaceBoolConstParams(cmd, spec.ConstParams)
	if spec.OutputRollout != "" {
		output.SetCommandRollout(cmd, spec.OutputRollout)
	}
	if spec.ConfirmFirst {
		if cmd.Annotations == nil {
			cmd.Annotations = map[string]string{}
		}
		cmd.Annotations[ConfirmFirstAnnotation] = "true"
	}
	installExecution(cmd, executionSpec{
		Flags:        spec.Flags,
		Constraints:  spec.Constraints,
		Positionals:  spec.Positionals,
		Safety:       spec.Safety,
		ConfirmFirst: spec.ConfirmFirst,
		ConstParams:  spec.ConstParams,
		Validate:     spec.Validate,
		RunE:         spec.RunE,
		Invoke:       spec.Invoke,
		ResultInvoke: spec.ResultInvoke,
		Orchestrate:  spec.Orchestrate,
		Wait:         spec.Contract.Wait,
		WaitPoll:     spec.WaitPoll,
		WaitEvents:   spec.WaitEvents,
	})
	return cmd
}

// executionSpec is private retained state for the existing RunE pipeline, not
// another authoring surface. Build-only fields stay on Cobra/ContractFinal.
// Keeping this separate from Spec also avoids allocating space for zeroed help
// and Contract fields in every command's execution closure.
type executionSpec struct {
	Flags        []FlagSpec
	Constraints  []Constraint
	Positionals  []PositionalSpec
	Safety       contract.SafetySpec
	ConfirmFirst bool
	ConstParams  map[string]any
	Validate     func(*cobra.Command, []string) error
	RunE         func(*cobra.Command, []string) error
	Invoke       func(*Ctx, map[string]any) error
	ResultInvoke func(*Ctx, map[string]any) (output.CommandResult, error)
	Orchestrate  func(*Ctx) error
	// Wait capability inputs, paired with Contract.Wait at construction.
	// They are carried here because the wait phase runs inside the dispatch
	// closure, which only sees the retained execution state.
	Wait       *contract.WaitSpec
	WaitPoll   func(ctx context.Context, c *Ctx) (wait.PollDoc, error)
	WaitEvents func(ctx context.Context, c *Ctx) (wait.EventStream, error)
}

func installExecution(cmd *cobra.Command, spec executionSpec) {
	// positionalArgs 由 runDeclaredPreflight 在同一次执行内校验并产出，
	// dispatch 直接复用：位置参数只解析一次，避免第二次解析靠忽略错误
	// 依赖 preflight 调用顺序这一隐式约定。
	var positionalArgs map[string]any
	var dispatch func(*cobra.Command, []string) error
	if spec.RunE != nil {
		dispatch = func(cmd *cobra.Command, args []string) error {
			if !spec.ConfirmFirst {
				if err := ConfirmSafety(cmd, spec.Safety); err != nil {
					return err
				}
			}
			return spec.RunE(cmd, args)
		}
	} else {
		dispatch = func(cmd *cobra.Command, args []string) error {
			ctx := newCtx(cmd, args, spec.Flags)
			if spec.Orchestrate != nil {
				if !spec.ConfirmFirst {
					if err := ConfirmSafety(cmd, spec.Safety); err != nil {
						return err
					}
				}
				return spec.Orchestrate(ctx)
			}
			toolArgs, err := BuildArgs(cmd, spec.Flags)
			if err != nil {
				return err
			}
			for key, value := range positionalArgs {
				toolArgs[key] = value
			}
			for key, value := range spec.ConstParams {
				toolArgs[key] = value
			}
			if !spec.ConfirmFirst {
				if err := ConfirmSafety(cmd, spec.Safety); err != nil {
					return err
				}
			}
			if spec.ResultInvoke != nil {
				if !output.UsesUnifiedResult(cmd) {
					return fmt.Errorf("command %q uses ResultInvoke without an active unified-result rollout", cmd.CommandPath())
				}
				waitTimeout, err := resolveWaitTimeout(cmd)
				if err != nil {
					return err
				}
				result, err := spec.ResultInvoke(ctx, toolArgs)
				if err != nil {
					return err
				}
				result, err = runDeclaredWaitPhase(cmd, args, spec, result, waitTimeout)
				if err != nil {
					return err
				}
				return output.StoreResult(cmd.Context(), result)
			}
			return spec.Invoke(ctx, toolArgs)
		}
	}
	validated := WithValidation(spec.Validate, dispatch)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		bound, err := runDeclaredPreflight(cmd, args, &spec)
		if err != nil {
			return err
		}
		positionalArgs = bound
		return validated(cmd, args)
	}
}
func cloneConstParams(params map[string]any) map[string]any {
	if params == nil {
		return nil
	}
	frozen := make(map[string]any, len(params))
	for key, value := range params {
		frozen[key] = value
	}
	return frozen
}

// ConfirmFirstAnnotation marks commands whose Spec declared ConfirmFirst. The
// delivery gate reads it to tell a declared guard-first command apart from an
// accidental confirm-before-validate inversion: guard-first is only legitimate
// when the declaration says so.
const ConfirmFirstAnnotation = "dws.contract.confirm_first"

// HasDeclaredConfirmFirst reports whether cmd was built from a Spec that
// declared ConfirmFirst.
func HasDeclaredConfirmFirst(cmd *cobra.Command) bool {
	return cmd != nil && cmd.Annotations != nil && cmd.Annotations[ConfirmFirstAnnotation] == "true"
}

// runDeclaredPreflight resolves inputs and runs structural checks before the
// shared WithValidation boundary executes Spec.Validate. It preserves the one
// order both dispatch paths share. ConfirmFirst is the declared opt-out for
// legacy guard-first commands: those confirm before parameter completeness is
// known. Keeping this in one function is deliberate — when the RunE escape
// hatch carried its own copy it silently dropped every declared check, so a
// spec could publish Required flags that nothing enforced. The returned map is
// the validated positional binding; installExecution threads it into toolArgs
// so positionals are parsed exactly once per execution.
func runDeclaredPreflight(cmd *cobra.Command, args []string, spec *executionSpec) (map[string]any, error) {
	if spec.ConfirmFirst {
		if err := ConfirmSafety(cmd, spec.Safety); err != nil {
			return nil, err
		}
	}
	// Input resolution rewrites explicit @file / stdin values in place so the
	// required/enum/constraint/Validate stages below check the payload content.
	if err := resolveInputFlags(cmd, spec.Flags); err != nil {
		return nil, err
	}
	if err := ValidateRequired(cmd, spec.Flags); err != nil {
		return nil, err
	}
	if err := ValidateEnums(cmd, spec.Flags); err != nil {
		return nil, err
	}
	if err := ValidateConstraints(cmd, spec.Flags, spec.Constraints); err != nil {
		return nil, err
	}
	positionalArgs, err := buildPositionalArgs(args, spec.Positionals)
	if err != nil {
		return nil, err
	}
	return positionalArgs, nil
}

// Wait-phase framework flags. They are registered natively on the leaf (never
// as FlagSpec) so they cannot leak into toolArgs / MCP payloads: --wait is a
// client-side execution modifier, not a backend parameter. On commands that
// did not declare Contract.Wait the flags do not exist, so passing --wait
// fails as an unknown flag instead of being silently ignored.
const (
	waitFlagName        = "wait"
	waitTimeoutFlagName = "wait-timeout"
	defaultWaitTimeoutS = 300
)

// DefaultWaitTimeoutSecs is the framework default for --wait-timeout when the
// declaration carries no reviewed default.
const DefaultWaitTimeoutSecs = defaultWaitTimeoutS

// normalizeWaitDecl rewrites the spec's declared Wait in place with its
// canonical form (contract.NormalizeWaitSpec): trimmed status values,
// duplicate/conflict rejection, defensive copy. The runtime wait phase and
// AttachContract both read spec.Contract.Wait, so normalizing once at
// construction guarantees the wait engine, the Schema wire, and the
// registered ContractFinal payload all see identical status tables — a
// padded declaration can no longer publish a Schema its own runtime treats
// as unknown statuses. An invalid declaration panics here, next to the
// authoring mistake, with the same message Validate reports.
func normalizeWaitDecl(spec *Spec) {
	decl := spec.Contract.Wait
	if decl == nil || strings.TrimSpace(decl.Mode) == "" {
		return
	}
	normalized, err := contract.NormalizeWaitSpec(decl, spec.Contract.Identity.CanonicalPath)
	if err != nil {
		panic(fmt.Sprintf("command %q has invalid Contract.Wait: %v", spec.Use, err))
	}
	spec.Contract.Wait = normalized
}

// validateWaitDecl enforces the declaration ⇄ implementation pairing at build
// time: a declared Contract.Wait without a WaitPoll hook is a capability the
// command can never honor, and a WaitPoll hook without the declaration has no
// flags or Schema capability to serve. The declaration also requires the
// ResultInvoke dispatcher: only the unified-result envelope can be closed
// into the terminal outcome (error.type "wait", exit code 8) and the timed-out
// pending form — legacy Invoke/Orchestrate/RunE paths emit their own output
// and would observe a failure terminal while still exiting 0. All three
// mismatches are programming errors.
func validateWaitDecl(spec Spec) {
	decl := spec.Contract.Wait
	declared := decl != nil && strings.TrimSpace(decl.Mode) != ""
	if !declared {
		if spec.WaitPoll != nil || spec.WaitEvents != nil {
			panic(fmt.Sprintf(
				"command %q sets a wait hook without declaring Contract.Wait: the wait flags and Schema capability come from the declaration",
				spec.Use))
		}
		return
	}
	if spec.ResultInvoke == nil {
		panic(fmt.Sprintf(
			"command %q declares Contract.Wait without ResultInvoke: wait closes the unified-result envelope, which legacy Invoke/Orchestrate/RunE paths cannot rewrite",
			spec.Use))
	}
	switch spec.OutputRollout {
	case output.RolloutUnifiedActive, output.RolloutUnifiedStable, output.RolloutUnifiedOnly:
	default:
		panic(fmt.Sprintf(
			"command %q declares Contract.Wait with output rollout %q: the wait phase closes the unified-result envelope, so the declaration requires a unified rollout (unified_active/stable/only); legacy_only and dual_validate would publish a capability that fails at dispatch",
			spec.Use, spec.OutputRollout))
	}
	mode := strings.TrimSpace(decl.Mode)
	needsPoll := mode == contract.WaitModePoll || mode == contract.WaitModeAuto
	needsEvent := mode == contract.WaitModeEvent || mode == contract.WaitModeAuto
	if needsPoll && spec.WaitPoll == nil {
		panic(fmt.Sprintf(
			"command %q declares wait mode %s but sets no WaitPoll: a declared wait capability must carry its runtime poll implementation",
			spec.Use, mode))
	}
	if needsEvent && spec.WaitEvents == nil {
		panic(fmt.Sprintf(
			"command %q declares wait mode %s but sets no WaitEvents: a declared event wait must carry its runtime subscription",
			spec.Use, mode))
	}
	if !needsPoll && spec.WaitPoll != nil {
		panic(fmt.Sprintf(
			"command %q declares wait mode %s but sets WaitPoll: the declaration decides which hooks run",
			spec.Use, mode))
	}
	if !needsEvent && spec.WaitEvents != nil {
		panic(fmt.Sprintf(
			"command %q declares wait mode %s but sets WaitEvents: the declaration decides which hooks run",
			spec.Use, mode))
	}
}

// registerWaitFlags adds --wait / --wait-timeout to a leaf that declared
// Contract.Wait. The timeout default is the reviewed declaration, falling
// back to DefaultWaitTimeoutSecs.
func registerWaitFlags(cmd *cobra.Command, spec Spec) {
	decl := spec.Contract.Wait
	if decl == nil || strings.TrimSpace(decl.Mode) == "" {
		return
	}
	cmd.Flags().Bool(waitFlagName, false,
		"等待到达命令声明的终态（如审批完成、导出结束）后再返回；未声明该能力的命令不接受此 flag")
	timeoutDefault := decl.DefaultTimeoutSecs
	if timeoutDefault <= 0 {
		timeoutDefault = DefaultWaitTimeoutSecs
	}
	cmd.Flags().Int(waitTimeoutFlagName, timeoutDefault,
		"等待超时秒数；超时以 pending 结束（异步受理不是失败）")
}

// validateWaitFlagCombination rejects --wait-timeout without --wait.
// Silently ignoring the timeout would let callers believe the command waited
// for a terminal state when it actually returned immediately. The check runs
// inside the dispatch closure, which sits below the WithValidation boundary,
// so the error must carry its own validation classification: a plain
// fmt.Errorf would be root-adapted to internal (exit 5) instead of the
// parameter-error contract (validation, exit 3).
func validateWaitFlagCombination(cmd *cobra.Command) error {
	if cmd.Flags().Changed(waitTimeoutFlagName) && !BoolFlag(cmd, waitFlagName) {
		return apperrors.NewValidation(fmt.Sprintf("--%s requires --%s: timeout without wait is silently ignored",
			waitTimeoutFlagName, waitFlagName), apperrors.WithReason("invalid_parameters"))
	}
	return nil
}

func resolveWaitTimeout(cmd *cobra.Command) (time.Duration, error) {
	if err := validateWaitFlagCombination(cmd); err != nil {
		return 0, err
	}
	if !BoolFlag(cmd, waitFlagName) {
		return 0, nil
	}
	secs := int64(waitTimeoutSecs(cmd))
	if secs <= 0 {
		return 0, apperrors.NewValidation(fmt.Sprintf(
			"参数 --%s 必须为正数", waitTimeoutFlagName), apperrors.WithReason("invalid_parameters"))
	}
	return waitTimeoutDuration(secs)
}

// runDeclaredWaitPhase runs the declared wait loop after a successful
// ResultInvoke dispatch and closes the accepted unified envelope into the
// wait outcome (validateWaitDecl guarantees the ResultInvoke pairing).
// Only a pending accepted result is waitable: success / failure / partial
// are already terminal and must be returned unchanged. Waiting on a
// business failure would let WithOutcome(..., success) overwrite it into
// an illegal success-with-error envelope.
func runDeclaredWaitPhase(cmd *cobra.Command, args []string, spec executionSpec, result output.CommandResult, timeout time.Duration) (output.CommandResult, error) {
	if !BoolFlag(cmd, waitFlagName) {
		return result, nil
	}
	if result == nil || result.Outcome() != output.OutcomePending {
		return result, nil
	}
	decl := spec.Wait
	ctx := newCtx(cmd, args, spec.Flags)
	outcome, err := runWaitLoop(cmd.Context(), decl, timeout, spec, ctx, result)
	if err != nil {
		return result, err
	}
	if outcome.TimedOut {
		cmd.PrintErrf("等待超时（%s）：当前状态 %q，未到达终态，以 pending 结束\n", timeout, outcome.Status)
		return output.WithOutcome(result, output.OutcomePending,
			output.WithOperationTimedOut(outcome.Status)), nil
	}
	if outcome.Outcome == contract.ResultOutcomeFailure {
		return output.WithOutcome(result, output.OutcomeFailure,
			output.WithOperationTerminalState(outcome.Status),
			output.WithErrorInfo(&output.ErrorInfo{
				Type:    "wait",
				Subtype: "terminal_failure",
				Message: fmt.Sprintf("等待到达失败终态：%s", outcome.Status),
			})), nil
	}
	return output.WithOutcome(result, output.OutcomeSuccess,
		output.WithOperationTerminalState(outcome.Status)), nil
}

// runWaitLoop executes the declared wait mode. One deadline spans the event
// phase and an auto-mode poll fallback (the inner loops run without their
// own timeouts and inherit this context's deadline). The deadline is
// forwarded to WaitPoll / WaitEvents and bound onto the cobra command so
// leaf I/O that reads either the hook ctx or Command().Context() is
// cancelled when --wait-timeout expires.
func runWaitLoop(parent context.Context, decl *contract.WaitSpec, timeout time.Duration, spec executionSpec, ctx *Ctx, result output.CommandResult) (wait.Outcome, error) {
	loopCtx := parent
	if timeout > 0 {
		var cancel context.CancelFunc
		loopCtx, cancel = context.WithTimeout(parent, timeout)
		defer cancel()
	}
	if ctx != nil && ctx.cmd != nil {
		prev := ctx.cmd.Context()
		ctx.cmd.SetContext(loopCtx)
		defer ctx.cmd.SetContext(prev)
	}
	mode := strings.TrimSpace(decl.Mode)
	if mode == contract.WaitModePoll {
		return wait.Run(loopCtx, wait.LoopSpec{
			StatusQuery: decl.StatusQuery,
			Terminal:    decl.Terminal,
			Pending:     decl.PendingValues,
		}, func(pollCtx context.Context) (wait.PollDoc, error) {
			return spec.WaitPoll(pollCtx, ctx)
		})
	}
	resource, err := waitResource(decl, result)
	if err != nil {
		return wait.Outcome{}, err
	}
	stream, err := spec.WaitEvents(loopCtx, ctx)
	if err == nil && stream == nil {
		// (nil, nil) from the leaf or a subscription adapter is a broken
		// subscription, not an event source: strict event mode fails
		// through the unified envelope instead of panicking inside
		// RunEvent's first Recv; auto mode falls back to polling like any
		// other subscription failure. A deadline that already expired
		// during subscribe still closes as timed-out pending via the
		// err != nil branch below (no poll fallback on an exhausted
		// shared deadline).
		if mode == contract.WaitModeAuto && loopCtx.Err() == nil {
			return pollWithSpec(loopCtx, decl, spec, ctx, "")
		}
		err = errors.New("subscription returned no stream")
	}
	if err != nil {
		if loopCtxErr := loopCtx.Err(); loopCtxErr != nil {
			if errors.Is(loopCtxErr, context.DeadlineExceeded) {
				// Subscribe blocked until the wait deadline: same contract as a
				// cancelled poll — close as timed-out pending, do not surface
				// ctx.Err() as a subscription failure (and do not poll-fallback
				// in auto mode; the shared deadline is already exhausted).
				return wait.Outcome{Outcome: contract.ResultOutcomePending, TimedOut: true}, nil
			}
			// Parent context was cancelled (e.g. Ctrl-C): propagate the
			// cancellation so the interruption exit semantics are preserved.
			return wait.Outcome{}, loopCtxErr
		}
		if mode == contract.WaitModeAuto {
			// Subscription failed before any event: fall back to polling
			// with no carried status (nothing was observed).
			return pollWithSpec(loopCtx, decl, spec, ctx, "")
		}
		return wait.Outcome{}, fmt.Errorf("wait: event subscription failed: %w", err)
	}
	eventSpec := wait.EventLoopSpec{
		StatusQuery: decl.StatusQuery,
		MatchField:  decl.MatchField,
		Terminal:    decl.Terminal,
		Pending:     decl.PendingValues,
	}
	outcome, err := wait.RunEvent(loopCtx, eventSpec, resource, stream)
	if err == nil {
		return outcome, nil
	}
	if mode == contract.WaitModeAuto && errors.Is(err, wait.ErrEventStreamEnded) {
		// Stream ended before a terminal status: fall back to polling under
		// the same deadline, carrying the event phase's last observed status.
		// A blocked fallback poll can consume the whole deadline without
		// ever returning a document; without the carried status the
		// timed-out envelope would regress meta.operation.state to the
		// accepted result's original state instead of the state the events
		// already proved.
		return pollWithSpec(loopCtx, decl, spec, ctx, outcome.Status)
	}
	return outcome, err
}

// pollWithSpec runs the poll loop for an auto-mode fallback. eventStatus is
// the last status the event phase observed before falling back ("" when the
// subscription itself failed, before any event). When the poll loop ends
// without observing a status of its own — a first poll that blocks until the
// shared deadline — the carried event status is adopted so the timed-out
// envelope keeps reporting the real last known state.
func pollWithSpec(loopCtx context.Context, decl *contract.WaitSpec, spec executionSpec, ctx *Ctx, eventStatus string) (wait.Outcome, error) {
	outcome, err := wait.Run(loopCtx, wait.LoopSpec{
		StatusQuery: decl.StatusQuery,
		Terminal:    decl.Terminal,
		Pending:     decl.PendingValues,
	}, func(pollCtx context.Context) (wait.PollDoc, error) {
		return spec.WaitPoll(pollCtx, ctx)
	})
	if eventStatus != "" && outcome.Status == "" {
		outcome.Status = eventStatus
	}
	return outcome, err
}

// waitResource resolves the resource identifier an event stream correlates
// against, from the accepted result data via the declared ResourceQuery.
// result.Data() returns any deep-copied business payload, which may be a
// map[string]any, struct, or struct pointer. We normalize via JSON round-trip
// to support all valid result types uniformly.
func waitResource(decl *contract.WaitSpec, result output.CommandResult) (string, error) {
	raw := result.Data()
	if raw == nil {
		return "", fmt.Errorf("wait: accepted result data is nil; cannot resolve resource %q", decl.ResourceQuery)
	}
	// Fast path: already a map.
	if data, ok := raw.(map[string]any); ok {
		resource, ok := wait.ExtractStatus(wait.PollDoc(data), decl.ResourceQuery)
		if !ok || strings.TrimSpace(resource) == "" {
			return "", fmt.Errorf("wait: resource query %q not found in accepted result data", decl.ResourceQuery)
		}
		return resource, nil
	}
	// Slow path: struct or struct pointer. Normalize via JSON round-trip.
	jsonBytes, err := json.Marshal(raw)
	if err != nil {
		return "", fmt.Errorf("wait: accepted result data cannot be serialized to JSON: %w", err)
	}
	var data map[string]any
	if err := json.Unmarshal(jsonBytes, &data); err != nil {
		return "", fmt.Errorf("wait: accepted result data is not an object; cannot resolve resource %q", decl.ResourceQuery)
	}
	resource, ok := wait.ExtractStatus(wait.PollDoc(data), decl.ResourceQuery)
	if !ok || strings.TrimSpace(resource) == "" {
		return "", fmt.Errorf("wait: resource query %q not found in accepted result data", decl.ResourceQuery)
	}
	return resource, nil
}

// waitTimeoutSecs resolves the effective timeout. The flag is registered
// with the reviewed declaration default (or the framework default).
func waitTimeoutSecs(cmd *cobra.Command) int {
	if value, err := cmd.Flags().GetInt(waitTimeoutFlagName); err == nil {
		if value > 0 || cmd.Flags().Changed(waitTimeoutFlagName) {
			return value
		}
	}
	return DefaultWaitTimeoutSecs
}

// maxWaitTimeoutSecs is the largest second count that still fits in a
// time.Duration. Multiplying a larger int by time.Second overflows to a
// non-positive duration, which would skip the deadline and wait forever.
const maxWaitTimeoutSecs = math.MaxInt64 / int64(time.Second)

// waitTimeoutDuration converts a resolved second count into the wait-phase
// deadline. Values that cannot be represented as a positive time.Duration
// are rejected as validation errors instead of silently disabling timeout.
func waitTimeoutDuration(secs int64) (time.Duration, error) {
	if secs <= 0 {
		return 0, apperrors.NewValidation(fmt.Sprintf(
			"参数 --%s 必须为正数", waitTimeoutFlagName), apperrors.WithReason("invalid_parameters"))
	}
	if secs > maxWaitTimeoutSecs {
		return 0, apperrors.NewValidation(fmt.Sprintf(
			"参数 --%s 取值 %d 超出可表示范围（最大 %d 秒）",
			waitTimeoutFlagName, secs, maxWaitTimeoutSecs))
	}
	return time.Duration(secs) * time.Second, nil
}

// validateDispatchDecl enforces "exactly one dispatcher" at build time. Like
// ValidateConstraintDecls this panics: a spec with no runnable body (or with two
// competing ones) is a programming error that every test and startup path should
// trip immediately, not a condition to surface at user run time.
func validateDispatchDecl(spec Spec) {
	declared := 0
	if spec.RunE != nil {
		declared++
	}
	if spec.Invoke != nil {
		declared++
	}
	if spec.ResultInvoke != nil {
		declared++
	}
	if spec.Orchestrate != nil {
		declared++
	}
	if declared != 1 {
		panic(fmt.Sprintf(
			"command %q must declare exactly one of RunE/Invoke/Orchestrate, got %d (ResultInvoke is also a dispatcher)",
			spec.Use, declared))
	}
	// ConfirmFirst only changes the ordering of a declared confirmation gate.
	if spec.ConfirmFirst && strings.TrimSpace(spec.Safety.Confirmation) != "user_required" {
		panic(fmt.Sprintf(
			"command %q sets ConfirmFirst but Safety.Confirmation is not user_required",
			spec.Use))
	}
}

func validateConstParamsDecl(spec Spec) {
	if len(spec.ConstParams) == 0 {
		return
	}
	if spec.Invoke == nil && spec.ResultInvoke == nil {
		panic(fmt.Sprintf("command %q ConstParams require Invoke or ResultInvoke", spec.Use))
	}
	for _, flag := range spec.Flags {
		key := bindKey(flag)
		if _, conflicts := spec.ConstParams[key]; conflicts {
			panic(fmt.Sprintf("command %q ConstParams key %q conflicts with flag --%s", spec.Use, key, flag.Name))
		}
	}
}

// validateSafetySpec rejects partial safety declarations. A zero value remains
// the historical read-only default, but once any field is authored all four
// independent Schema dimensions must be explicit.
func validateSafetySpec(spec Spec) {
	safety := spec.Safety
	fields := []struct {
		name  string
		value string
	}{
		{"Safety.Effect", safety.Effect},
		{"Safety.Risk", safety.Risk},
		{"Safety.Confirmation", safety.Confirmation},
		{"Safety.Idempotency", safety.Idempotency},
	}
	declared := false
	for _, field := range fields {
		if strings.TrimSpace(field.value) != "" {
			declared = true
			break
		}
	}
	if !declared {
		return
	}
	missing := make([]string, 0, len(fields))
	for _, field := range fields {
		if strings.TrimSpace(field.value) == "" {
			missing = append(missing, field.name)
		}
	}
	if len(missing) > 0 {
		panic(fmt.Sprintf(
			"command %q declares partial SafetySpec; missing %s: safety fields are independent and are never inferred from one another",
			spec.Use, strings.Join(missing, ", ")))
	}
}

// RegisterFlags registers every flag (plus hidden aliases and MarkFlagRequired)
// declared by the spec set onto cmd.
func RegisterFlags(cmd *cobra.Command, flags []FlagSpec) {
	for _, flag := range flags {
		// MarkFlagRequired only knows the main name: a user passing a declared
		// alias would get Cobra's "required flag(s) not set" even though the
		// framework validation considers the alias provided. The combination is
		// unsupported and rejected at build time.
		if flag.MarkRequired && len(flag.Aliases) > 0 {
			panic(fmt.Sprintf(
				"flag %q: MarkRequired cannot be combined with Aliases: cobra MarkFlagRequired only recognizes the main name, so a value passed via an alias would be rejected",
				flag.Name))
		}
		registerFlagP(cmd, flag.Kind, flag.Name, flag.Shorthand, flag.Default, flag.Usage)
		// Aliases are registered with the main flag's Kind, otherwise an integer
		// alias's value would never be readable (silently dropped).
		for _, alias := range flag.Aliases {
			RegisterFlag(cmd, flag.Kind, alias, "", flag.Usage+" (alias)")
			_ = cmd.Flags().MarkHidden(alias)
			AnnotateFlagAlias(cmd, alias, flag.Name)
		}
		if flag.MarkRequired {
			_ = cmd.MarkFlagRequired(flag.Name)
		}
		if flag.Hidden {
			_ = cmd.Flags().MarkHidden(flag.Name)
		}
	}
}

// AnnotateFlagAlias records framework-owned evidence that aliasName is a hidden
// compatibility alias for canonicalName. It is for commands that already own
// their Cobra flag registration outside FlagSpec but still need the same
// interface-snapshot alias contract as FlagSpec.Aliases.
func AnnotateFlagAlias(cmd *cobra.Command, aliasName, canonicalName string) {
	if cmd == nil {
		return
	}
	registered := cmd.Flags().Lookup(aliasName)
	if registered == nil {
		return
	}
	runtimeannotate.SetFlagAnnotation(
		registered,
		runtimeannotate.AnnotationFlagAliasOf,
		canonicalName,
	)
	runtimeannotate.SetFlagAnnotation(
		registered,
		runtimeannotate.AnnotationFlagAliasOrigin,
		runtimeannotate.FlagAliasOriginCorecmdV1,
	)
}

// RegisterFlag registers one flag by Kind. Default is applied at registration
// for every kind so --help DefValue matches the declared fallback.
// Malformed KindInt / KindBool Default values panic at registration (fail-closed)
// instead of silently degrading to 0 / false.
func RegisterFlag(cmd *cobra.Command, kind FlagKind, name, def, usage string) {
	registerFlagP(cmd, kind, name, "", def, usage)
}

func registerFlagP(cmd *cobra.Command, kind FlagKind, name, shorthand, def, usage string) {
	switch kind {
	case KindInt:
		defInt := 0
		if def != "" {
			v, err := strconv.Atoi(def)
			if err != nil {
				panic(fmt.Sprintf("flag %q: invalid KindInt Default %q", name, def))
			}
			defInt = v
		}
		cmd.Flags().IntP(name, shorthand, defInt, usage)
	case KindBool:
		defBool := false
		if def != "" {
			switch def {
			case "true":
				defBool = true
			case "false":
				defBool = false
			default:
				panic(fmt.Sprintf("flag %q: invalid KindBool Default %q (want \"true\" or \"false\")", name, def))
			}
		}
		cmd.Flags().BoolP(name, shorthand, defBool, usage)
	case KindStringSlice:
		var defaults []string
		if value := strings.TrimSpace(def); value != "" {
			defaults = strings.Split(value, ",")
		}
		value := &commandStringSliceValue{values: defaults}
		cmd.Flags().VarP(value, name, shorthand, usage)
	default:
		cmd.Flags().StringP(name, shorthand, def, usage)
	}
}

// commandStringSliceValue preserves pflag's StringSlice contract while
// avoiding encoding/csv's 4 KiB writer allocation for the overwhelmingly
// common empty default. pflag calls String during every flag registration to
// capture DefValue, so the stock implementation otherwise pays that buffer for
// every complete-tree build before any command executes.
type commandStringSliceValue struct {
	values  []string
	changed bool
}

func (s *commandStringSliceValue) Set(raw string) error {
	values, err := readCommandStringSlice(raw)
	if err != nil {
		return err
	}
	if !s.changed {
		s.values = values
	} else {
		s.values = append(s.values, values...)
	}
	s.changed = true
	return nil
}

func (*commandStringSliceValue) Type() string { return "stringSlice" }

func (s *commandStringSliceValue) String() string {
	if s == nil || len(s.values) == 0 {
		return "[]"
	}
	var buffer bytes.Buffer
	writer := csv.NewWriter(&buffer)
	_ = writer.Write(s.values)
	writer.Flush()
	return "[" + strings.TrimSuffix(buffer.String(), "\n") + "]"
}

func (s *commandStringSliceValue) Append(value string) error {
	s.values = append(s.values, value)
	return nil
}

func (s *commandStringSliceValue) Replace(values []string) error {
	s.values = values
	return nil
}

func (s *commandStringSliceValue) GetSlice() []string {
	return s.values
}

func readCommandStringSlice(raw string) ([]string, error) {
	if raw == "" {
		return []string{}, nil
	}
	return csv.NewReader(strings.NewReader(raw)).Read()
}

// ValidateRequired reproduces the handwritten required semantics: plain Required
// flags report a unified "missing required flag(s)" error; Required flags with
// EnvVar/RequiredHint report their hint separately. The plain group is checked
// before the env group to preserve the handwritten order. Both groups use the
// declared "main flag → alias → env" fallback: a compatible alias counts as
// provided. Shortcut mode keeps its stricter contract: it demands an explicit
// token, so the main flag or an alias must be Changed on the command line — a
// registration default does not satisfy it.
func ValidateRequired(cmd *cobra.Command, flags []FlagSpec) error {
	for _, flag := range flags {
		if flag.ValidationMode != ValidationShortcut {
			continue
		}
		if flag.Required {
			if !flagNameProvided(cmd, flag) {
				message := strings.TrimSpace(flag.RequiredError)
				if message == "" {
					message = fmt.Sprintf("缺少必填参数 --%s", flag.Name)
				}
				return apperrors.NewValidation(message)
			}
			switch flag.Kind {
			case KindStringSlice:
				if !sliceHasValue(sliceValue(cmd, flag)) {
					return apperrors.NewValidation(fmt.Sprintf("必填参数 --%s 不能为空", flag.Name))
				}
			case KindString:
				if strings.TrimSpace(EffectiveValue(cmd, flag)) == "" {
					return apperrors.NewValidation(fmt.Sprintf("必填参数 --%s 不能为空", flag.Name))
				}
			}
		}
		if err := validateEnum(cmd, flag); err != nil {
			return err
		}
	}

	var plain []string
	for _, flag := range flags {
		if flag.Required && flag.ValidationMode != ValidationShortcut &&
			flag.EnvVar == "" && flag.RequiredHint == "" && !hasEffectiveValue(cmd, flag) {
			plain = append(plain, flag.Name)
		}
	}
	if err := cmdutil.MissingRequiredFlagsError(cmd, plain...); err != nil {
		return apperrors.NewValidation(
			err.Error(),
			apperrors.WithReason("missing_required_flags"),
		)
	}
	for _, flag := range flags {
		if !flag.Required || flag.ValidationMode == ValidationShortcut ||
			(flag.EnvVar == "" && flag.RequiredHint == "") {
			continue
		}
		if !hasEffectiveValue(cmd, flag) {
			hint := flag.RequiredHint
			if hint == "" {
				hint = fmt.Sprintf("flag --%s is required", flag.Name)
			}
			return apperrors.NewValidation(hint)
		}
	}
	return nil
}

// ValidateEnums enforces the accepted values declared on changed flags. A
// registration default does not trigger validation, matching Shortcut's
// historical behavior.
func ValidateEnums(cmd *cobra.Command, flags []FlagSpec) error {
	for _, flag := range flags {
		if flag.ValidationMode == ValidationShortcut {
			continue
		}
		if err := validateEnum(cmd, flag); err != nil {
			return err
		}
	}
	return nil
}

// validateEnum enforces the declared accepted values. Explicit CLI tokens
// (main name or alias) are always validated. An env-sourced value is validated
// too when the flag was not explicitly provided but resolves a non-empty
// EnvVar value: the env path feeds Required checks and BuildArgs, so an
// out-of-enum env value must not ship to the backend (bool flags are skipped —
// booleans have no env fallback). Env still never counts as "provided" for
// explicit-token checks; this only closes the enum gap. Registration defaults
// remain unvalidated.
func validateEnum(cmd *cobra.Command, flag FlagSpec) error {
	if len(flag.Enum) == 0 {
		return nil
	}
	var values []string
	switch {
	case flagNameProvided(cmd, flag):
		if flag.Kind == KindStringSlice {
			values = sliceValue(cmd, flag)
		} else {
			values = []string{EffectiveValue(cmd, flag)}
		}
	case flag.Kind != KindBool && flag.Kind != KindStringSlice && flag.EnvVar != "":
		// Not explicitly provided: validate the env fallback when it resolves
		// a non-empty string-ish value. Slices never consume env (explicit
		// tokens only), and a value invalid for the flag kind — e.g. a
		// non-integer env value on KindInt — is left to the integer parse
		// path, which reports the precise error.
		if env := strings.TrimSpace(requestEnvValue(cmd, flag.EnvVar)); env != "" {
			values = []string{env}
		}
	}
	for _, value := range values {
		value = strings.TrimSpace(value)
		valid := false
		for _, allowed := range flag.Enum {
			if value == allowed {
				valid = true
				break
			}
		}
		if !valid {
			return apperrors.NewValidation(fmt.Sprintf(
				"参数 --%s 取值 %q 不合法，允许值：%s",
				flag.Name, value, strings.Join(flag.Enum, ", ")))
		}
	}
	return nil
}

// flagNameProvided reports whether the flag was explicitly passed on the
// command line under its main name or any declared alias. Registration
// defaults and environment variables do not count as provided: those feed the
// effective-value chain, not the explicit-token checks used by Shortcut
// Required. validateEnum additionally validates a resolved EnvVar value, but
// env still never counts as provided.
func flagNameProvided(cmd *cobra.Command, flag FlagSpec) bool {
	if cmd.Flags().Changed(flag.Name) {
		return true
	}
	for _, alias := range flag.Aliases {
		if cmd.Flags().Changed(alias) {
			return true
		}
	}
	return false
}

// hasEffectiveValue decides whether a Required flag is satisfied, matching the
// BuildArgs entry predicate (KindInt non-zero, string non-empty, KindBool
// explicitly provided, KindStringSlice has a non-empty element). Integer parse
// failure counts as provided so BuildArgs reports the precise invalid-integer
// error.
func hasEffectiveValue(cmd *cobra.Command, flag FlagSpec) bool {
	switch flag.Kind {
	case KindInt:
		v, err := integerValue(cmd, flag)
		if err != nil {
			return true
		}
		return v != 0
	case KindBool:
		// Bool presence is any declared name changed (booleans have no
		// env/default fallback semantics).
		return flagNameProvided(cmd, flag)
	case KindStringSlice:
		return sliceValue(cmd, flag) != nil
	}
	return EffectiveValue(cmd, flag) != ""
}

// sliceValue reads a list flag's effective value by "explicit main flag →
// explicit alias" order: elements are TrimSpace'd and empties dropped, and an
// all-empty result counts as not provided (returns nil). Lists do not
// participate in the env/Default fallback chain.
func sliceValue(cmd *cobra.Command, flag FlagSpec) []string {
	names := append([]string{flag.Name}, flag.Aliases...)
	for _, name := range names {
		if !cmd.Flags().Changed(name) {
			continue
		}
		raw, _ := cmd.Flags().GetStringSlice(name)
		var out []string
		for _, value := range raw {
			if value = strings.TrimSpace(value); value != "" {
				out = append(out, value)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// bindKey is the toolArgs key for a flag: the declared Bind, or the flag name
// converted kebab-to-camel.
//
// The alternative default — sending the kebab name verbatim — is accepted by no
// backend, so a forgotten Bind used to produce a silently wrong payload key;
// deriving it makes that failure mode correct instead.
//
// It is deliberately *not* a licence to drop the explicit declarations: Bind is
// also the declared source of the Schema property mapping, and relying on this
// derivation downgrades that field's provenance to flag_name_inference, which
// the "declared or annotated, never inference-only" rule forbids (measured:
// dropping the 93 mechanical declarations produced 552 lines of catalog drift).
func bindKey(flag FlagSpec) string {
	if flag.Bind != "" {
		return flag.Bind
	}
	parts := strings.Split(flag.Name, "-")
	if len(parts) <= 1 {
		return flag.Name
	}
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}

// BuildArgs assembles toolArgs from the flag set by binding relationship.
func BuildArgs(cmd *cobra.Command, flags []FlagSpec) (map[string]any, error) {
	toolArgs := map[string]any{}
	for _, flag := range flags {
		bind := bindKey(flag)
		if flag.Kind == KindInt {
			v, err := integerValue(cmd, flag)
			if err != nil {
				return nil, apperrors.NormalizeValidation(
					err,
					apperrors.WithReason("invalid_flag_value"),
				)
			}
			// ArgDefault floors values < 1 (cursor page-size: 0/-1 → default).
			if v < 1 && flag.ArgDefault != "" {
				parsed, err := strconv.ParseInt(flag.ArgDefault, 10, 64)
				if err != nil {
					return nil, fmt.Errorf("flag --%s: invalid ArgDefault %q", flag.Name, flag.ArgDefault)
				}
				v = parsed
			}
			// Keep "non-zero only" (putInt semantics).
			if v != 0 {
				toolArgs[bind] = int(v)
			}
			continue
		}
		if flag.Kind == KindBool {
			// Existing booleans remain Changed-only. A declared ArgDefault opts
			// this parameter into a required wire value without opting the user
			// into a different boolean choice or altering flag presence.
			if flagNameProvided(cmd, flag) {
				v, _ := cmd.Flags().GetBool(flag.Name)
				if !cmd.Flags().Changed(flag.Name) {
					for _, alias := range flag.Aliases {
						if cmd.Flags().Changed(alias) {
							v, _ = cmd.Flags().GetBool(alias)
							break
						}
					}
				}
				toolArgs[bind] = v
			} else if flag.ArgDefault != "" {
				v, err := strconv.ParseBool(flag.ArgDefault)
				if err != nil {
					return nil, fmt.Errorf("flag --%s: invalid boolean ArgDefault %q", flag.Name, flag.ArgDefault)
				}
				toolArgs[bind] = v
			}
			continue
		}
		if flag.Kind == KindStringSlice {
			if v := sliceValue(cmd, flag); v != nil {
				toolArgs[bind] = v
			}
			continue
		}
		effective := EffectiveValue(cmd, flag)
		if effective == "" && flag.ArgDefault != "" {
			effective = flag.ArgDefault
		}
		if effective == "" && flag.OmitEmpty {
			continue
		}
		if flag.Transform != nil || flag.TransformContext != nil {
			var value any
			var err error
			if flag.TransformContext != nil {
				value, err = flag.TransformContext(cmd.Context(), effective)
			} else {
				value, err = flag.Transform(effective)
			}
			if err != nil {
				return nil, apperrors.NormalizeValidation(
					err,
					apperrors.WithReason("invalid_flag_value"),
				)
			}
			// Required is checked on the pre-transform string. A transform that
			// collapses separator-only input ("," / ";") to nil/empty must still
			// fail required flags locally — otherwise BuildArgs would omit the
			// key and ConfirmFirst write paths could reach the backend.
			if value == nil || emptyTransformResult(value) {
				if flag.Required {
					message := strings.TrimSpace(flag.RequiredHint)
					if message == "" {
						message = strings.TrimSpace(flag.RequiredError)
					}
					if message == "" {
						message = fmt.Sprintf("必填参数 --%s 不能为空", flag.Name)
					}
					return nil, apperrors.NewValidation(message)
				}
				continue
			}
			toolArgs[bind] = value
			continue
		}
		toolArgs[bind] = effective
	}
	return toolArgs, nil
}

// emptyTransformResult reports whether a Transform produced an empty payload
// that must not satisfy a Required flag (nil is handled by the caller).
func emptyTransformResult(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v) == ""
	case []string:
		return len(v) == 0
	case []any:
		return len(v) == 0
	default:
		return false
	}
}

// EffectiveValue reads the value by "explicit main flag → alias → env →
// registration default" order (string form, integers uniformly formatted);
// Trim TrimSpace's the result.
func EffectiveValue(cmd *cobra.Command, flag FlagSpec) string {
	v := rawValue(cmd, flag)
	if flag.Trim {
		v = strings.TrimSpace(v)
	}
	return v
}

// rawValue reads the un-trimmed effective value. The main flag wins only when
// explicitly provided (Changed) and non-empty; the registration default is
// demoted to a chain tail and no longer shadows aliases/env. When Trim is set,
// candidates are judged empty after trimming, so whitespace-only and empty fall
// through to the next fallback level.
func rawValue(cmd *cobra.Command, flag FlagSpec) string {
	usable := func(v string) bool {
		if flag.Trim {
			v = strings.TrimSpace(v)
		}
		return v != ""
	}
	if cmd.Flags().Changed(flag.Name) {
		if v := flagString(cmd, flag.Kind, flag.Name); usable(v) {
			return v
		}
	}
	for _, alias := range flag.Aliases {
		if !cmd.Flags().Changed(alias) {
			continue
		}
		if v := flagString(cmd, flag.Kind, alias); usable(v) {
			return v
		}
	}
	if flag.EnvVar != "" {
		if v := requestEnvValue(cmd, flag.EnvVar); usable(v) {
			return v
		}
	}
	return flag.Default
}

// flagString reads a flag by registered type and normalizes to string form so
// integer flags can reuse the same fallback chain (required checks, aliases, env).
func flagString(cmd *cobra.Command, kind FlagKind, name string) string {
	switch kind {
	case KindInt:
		v, _ := cmd.Flags().GetInt(name)
		return strconv.Itoa(v)
	default:
		return cmdutil.MustGetFlag(cmd, name)
	}
}

// integerValue reads an integer flag's effective value by the fallback chain; an
// env-provided string must be parseable, otherwise it errors rather than
// silently dropping.
func integerValue(cmd *cobra.Command, flag FlagSpec) (int64, error) {
	raw := EffectiveValue(cmd, flag)
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("flag --%s: invalid integer value %q", flag.Name, raw)
	}
	return v, nil
}

// ValidateConstraintDecls validates constraint declarations at build time: an
// unknown kind, an under-sized flag group, or a reference to an undeclared flag
// is a programming error and panics so any test/startup path fails immediately
// rather than at user runtime. use is only used for the panic message.
func ValidateConstraintDecls(use string, flags []FlagSpec, constraints []Constraint) {
	declared := map[string]bool{}
	for _, flag := range flags {
		declared[flag.Name] = true
	}
	for _, constraint := range constraints {
		switch constraint.Kind {
		case AtLeastOne, ExactlyOne, MutuallyExclusive:
			if len(constraint.Flags) < 2 {
				panic(fmt.Sprintf("command %q: constraint %s needs at least two flags", use, constraint.Kind))
			}
		case Custom:
			if len(constraint.Flags) < 1 {
				panic(fmt.Sprintf("command %q: constraint %s needs at least one flag", use, constraint.Kind))
			}
			if strings.TrimSpace(constraint.Description) == "" {
				panic(fmt.Sprintf("command %q: custom constraint requires a description", use))
			}
		default:
			panic(fmt.Sprintf("command %q: unknown constraint kind %q", use, constraint.Kind))
		}
		for _, name := range constraint.Flags {
			if !declared[name] {
				panic(fmt.Sprintf("command %q: constraint %s references undeclared flag %q", use, constraint.Kind, name))
			}
		}
	}
}

// constraintProvided decides whether a flag is "provided" for constraint
// purposes: an explicit main flag, explicit alias, or env var counts; the
// registration default/ArgDefault does not — otherwise a defaulted flag would
// always satisfy at_least_one and always trip mutually_exclusive. KindBool
// counts Changed on any declared name (booleans have no env fallback
// semantics).
func constraintProvided(cmd *cobra.Command, flag FlagSpec) bool {
	switch flag.Kind {
	case KindBool:
		return flagNameProvided(cmd, flag)
	case KindStringSlice:
		if cmd.Flags().Changed(flag.Name) {
			if v, _ := cmd.Flags().GetStringSlice(flag.Name); sliceHasValue(v) {
				return true
			}
		}
		for _, alias := range flag.Aliases {
			if !cmd.Flags().Changed(alias) {
				continue
			}
			if v, _ := cmd.Flags().GetStringSlice(alias); sliceHasValue(v) {
				return true
			}
		}
		return false
	}
	usable := func(v string) bool { return strings.TrimSpace(v) != "" }
	if cmd.Flags().Changed(flag.Name) && usable(flagString(cmd, flag.Kind, flag.Name)) {
		return true
	}
	for _, alias := range flag.Aliases {
		if cmd.Flags().Changed(alias) && usable(flagString(cmd, flag.Kind, alias)) {
			return true
		}
	}
	return flag.EnvVar != "" && usable(requestEnvValue(cmd, flag.EnvVar))
}

// ValidateConstraints enforces the relationship constraints. Error wording
// matches the shortcut framework's RuntimeContext.AtLeastOne/ExactlyOne/
// MutuallyExclusive verbatim, so atomic commands and smart shortcuts fail
// identically for users and agents.
func ValidateConstraints(cmd *cobra.Command, flags []FlagSpec, constraints []Constraint) error {
	flagsByName := map[string]FlagSpec{}
	for _, flag := range flags {
		flagsByName[flag.Name] = flag
	}
	for _, constraint := range constraints {
		var set []string
		for _, name := range constraint.Flags {
			provided := constraintProvided(cmd, flagsByName[name])
			if constraint.PresenceOnly {
				provided = flagNameProvided(cmd, flagsByName[name])
			}
			if provided {
				set = append(set, name)
			}
		}
		switch constraint.Kind {
		case AtLeastOne:
			if len(set) == 0 {
				return apperrors.NewValidation(fmt.Sprintf(
					"请至少指定 %s 之一", dashed(constraint.Flags)))
			}
		case ExactlyOne:
			switch len(set) {
			case 1:
			case 0:
				return apperrors.NewValidation(fmt.Sprintf("请指定 %s 之一", dashed(constraint.Flags)))
			default:
				return apperrors.NewValidation(fmt.Sprintf(
					"参数 %s 只能指定其一（当前指定了 %s）", dashed(constraint.Flags), dashed(set)))
			}
		case MutuallyExclusive:
			if len(set) > 1 {
				return apperrors.NewValidation(fmt.Sprintf(
					"参数 %s 互斥，只能指定其一（当前指定了 %s）", dashed(constraint.Flags), dashed(set)))
			}
		case Custom:
			// The declaration is published and rendered in help. Its actual
			// command-specific rule remains owned by Spec.Validate.
		}
	}
	return nil
}

// ConfirmSafety enforces the command's declared confirmation requirement.
// Effect, risk and idempotency are metadata only and never imply confirmation.
// Semantics:
//
//   - read-only, --dry-run, --yes, or --user-say-yes → nil (proceed);
//   - interactive yes/y → nil;
//   - interactive decline → validation "用户取消了操作" (existing command path);
//   - no interactive answer (EOF / closed stdin) → confirmation_required.
//
// EOF must not be treated as decline: that silently drops writes in agent/CI.
// Prompt text is terminal-gated; a readable piped answer is still honored for
// non-Sheet leaves. Sheet destructive commands keep a separate --yes-only
// outer gate (helpers.protectSheetMutationCommand) so agents cannot authorize
// those via stdin alone.
func ConfirmSafety(cmd *cobra.Command, safety contract.SafetySpec) error {
	if strings.TrimSpace(safety.Confirmation) != "user_required" ||
		confirmationBypass(cmd) {
		return nil
	}
	if execctx.IsServerMode(cmd.Context()) {
		return confirmationRequiredError(cmd.CommandPath())
	}
	// Only print the interactive prompt on a real terminal. In non-interactive
	// environments (agent/CI: pipe, closed stdin, /dev/null) the prompt is
	// noise on stderr ahead of the structured confirmation_required error —
	// callers there should pass --yes/--dry-run. A piped answer
	// (printf 'yes\n' | cmd) is still honored for general ConfirmSafety; Sheet
	// mutations additionally require --yes via protectSheetMutationCommand.
	if stdinIsTerminalFn(cmd.InOrStdin()) {
		fmt.Fprintf(
			cmd.ErrOrStderr(),
			"即将执行 %s（effect=%s, risk=%s），确认继续？(yes/no): ",
			cmd.CommandPath(), strings.TrimSpace(safety.Effect), strings.TrimSpace(safety.Risk),
		)
	}
	reader := bufio.NewReader(cmd.InOrStdin())
	answer, err := reader.ReadString('\n')
	if errors.Is(err, io.EOF) && strings.TrimSpace(answer) == "" {
		return confirmationRequiredError(cmd.CommandPath())
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return confirmationRequiredError(cmd.CommandPath())
	}
	answer = strings.TrimSpace(strings.ToLower(answer))
	if answer == "yes" || answer == "y" {
		return nil
	}
	return apperrors.NewValidation("用户取消了操作")
}

// stdinIsTerminalFn is the ConfirmSafety TTY probe. Tests may stub it; production
// keeps the real ioctl-backed check.
var stdinIsTerminalFn = stdinIsTerminal

// stdinIsTerminal reports whether the given input is a real terminal. Only
// *os.File inputs can be terminals; cobra SetIn buffers and other readers are
// treated as non-interactive. An ioctl-level TTY check is required — a plain
// character-device stat would misclassify redirects like `< /dev/null`.
func stdinIsTerminal(in io.Reader) bool {
	file, ok := in.(*os.File)
	if !ok {
		return false
	}
	fd := file.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

func confirmationRequiredError(operation string) error {
	return apperrors.NewValidation(
		fmt.Sprintf("%s 需要用户确认，当前环境无法交互；加 --dry-run 预览，或确认后加 --yes 执行", operation),
		apperrors.WithReason("confirmation_required"),
		apperrors.WithHint("非交互环境（agent/CI）必须显式传入 --yes，不能依赖 stdin 提示"),
		apperrors.WithActions("确认目标与变更影响", "以相同参数追加 --yes 执行"),
	)
}

// BoolFlag robustly reads a bool flag that may live on the command, its
// inherited flags, or the root's persistent flags (e.g. root-injected global
// --yes / --dry-run).
//
// It ORs across flagsets, matching confirmationBypass. Returning the first
// resolving flagset instead let a leaf-local --dry-run (default false) shadow a
// root persistent --dry-run=true, so confirmation could be bypassed as a dry run
// while Ctx.DryRun() reported false — a real write with no confirmation.
func BoolFlag(cmd *cobra.Command, name string) bool {
	if cmd == nil {
		return false
	}
	for _, get := range boolFlagGetters(cmd) {
		if v, err := get(name); err == nil && v {
			return true
		}
	}
	return false
}

// confirmationBypass reports whether any flagset on the command tree has
// --yes / --dry-run / --user-say-yes set true. BoolFlag already ORs across
// flagsets, so a leaf-local --dry-run defaulting to false cannot shadow a
// root persistent --dry-run=true (markdown overwrite / agent global dry-run).
func confirmationBypass(cmd *cobra.Command) bool {
	for _, name := range []string{"yes", "dry-run", "user-say-yes"} {
		if BoolFlag(cmd, name) {
			return true
		}
	}
	return false
}

func boolFlagGetters(cmd *cobra.Command) []func(string) (bool, error) {
	if cmd == nil {
		return nil
	}
	getters := []func(string) (bool, error){
		cmd.Flags().GetBool,
		cmd.InheritedFlags().GetBool,
	}
	if root := cmd.Root(); root != nil {
		getters = append(getters, root.PersistentFlags().GetBool)
	}
	return getters
}

// embedContractIntoSchema projects Spec declaration onto the live Cobra
// leaf as the final Schema payload (dws.schema.*). Assembly pass-throughs
// these annotations; declared fields are the final source with no parallel
// authority.
func embedContractIntoSchema(cmd *cobra.Command, spec Spec) {
	if spec.ParameterProjection == ProjectCobraParameters {
		for _, flag := range spec.Flags {
			name := strings.TrimSpace(flag.Name)
			if name == "" || flag.Hidden {
				continue
			}
			if flag.Required || flag.MarkRequired {
				runtimeannotate.AnnotateRuntimeRequiredFlags(cmd, name)
			}
			if len(flag.Enum) > 0 {
				runtimeannotate.AnnotateRuntimeFlagEnum(cmd, name, flag.Enum...)
			}
			// Same class as Enum: a declared rule the collected identity
			// cannot derive. Without it a credential that is mandatory under
			// one identity is published as plainly optional.
			if flag.RequiredWhen != "" {
				runtimeannotate.AnnotateRuntimeFlagRequiredWhen(cmd, name, flag.RequiredWhen)
			}
		}
		embedContractDecl(cmd, spec)
		return
	}

	runtimeannotate.AnnotateRuntimeContract(cmd)
	required := make([]string, 0, len(spec.Flags))
	for _, flag := range spec.Flags {
		name := strings.TrimSpace(flag.Name)
		if name == "" || flag.Hidden {
			continue
		}
		requiredFlag := flag.Required || flag.MarkRequired
		runtimeannotate.AnnotateRuntimeFlag(cmd, name, strings.TrimSpace(flag.Bind), flagKindSchemaType(flag.Kind), requiredFlag)
		desc := strings.TrimSpace(flag.SchemaDescription)
		if desc == "" {
			desc = strings.TrimSpace(flag.Usage)
		}
		if desc != "" {
			runtimeannotate.AnnotateRuntimeFlagDescription(cmd, name, desc)
		}
		if flag.RequiredWhen != "" {
			runtimeannotate.AnnotateRuntimeFlagRequiredWhen(cmd, name, flag.RequiredWhen)
		}
		if flag.Format != "" {
			runtimeannotate.AnnotateRuntimeFlagFormat(cmd, name, flag.Format)
		}
		if flag.Example != "" {
			runtimeannotate.AnnotateRuntimeFlagExample(cmd, name, flag.Example)
		}
		if len(flag.Enum) > 0 {
			runtimeannotate.AnnotateRuntimeFlagEnum(cmd, name, flag.Enum...)
		}
		if requiredFlag {
			required = append(required, name)
		}
	}
	runtimeannotate.AnnotateRuntimeRequiredFlags(cmd, required...)
	embedContractDecl(cmd, spec)
}

// embedContractDecl does a light runtime write: only when ContractDecl is authored,
// convert once through contractfinal.RegisterRuntimeContractFinal (annotate + store).
func embedContractDecl(cmd *cobra.Command, spec Spec) {
	if spec.Contract.empty() {
		return
	}
	attachContractPayload(cmd, spec.Safety, spec.Contract, spec.Short, spec.Long)
}

// AttachContract registers a ContractFinal overlay on an existing leaf without
// replacing its RunE/Execute body. Used to migrate reviewed facts onto helpers
// while keeping execution substance frozen. Overwrites any prior ContractFinal
// on cmd; does not alter an already-installed ConfirmSafety closure.
//
// Production registration always goes through contractfinal.RegisterRuntimeContractFinal
// (annotate + store). Do not call the store/Register APIs except via
// contractfinal — no cli-root wrapper exists.
//
// Title/Description stored on the payload are the declared Contract values
// only. Catalog assembly may prefer Cobra Long for delivered description
// (Short never enters description) and must stamp provenance to the real
// winner (cobra_help vs contract_final). Declared Title still wins over Short.
//
// Contract.Wait is rejected here: this overlay path has no Spec, so there is
// nowhere to pair the WaitPoll / WaitEvents hooks, register --wait /
// --wait-timeout, or run the wait phase — publishing the declaration would
// advertise a capability the CLI rejects at flag parse (declaration ⇄ runtime
// drift). Commands that declare wait must be built through the managed New
// construction, which validates the pairing and owns the wait phase.
func AttachContract(cmd *cobra.Command, safety contract.SafetySpec, decl ContractDecl, short, long string) {
	if decl.Wait != nil && strings.TrimSpace(decl.Wait.Mode) != "" {
		name := "<nil>"
		if cmd != nil {
			name = cmd.Name()
		}
		panic(fmt.Sprintf(
			"command %q declares Contract.Wait on AttachContract: the overlay path cannot run it (no WaitPoll/WaitEvents pairing, no --wait/--wait-timeout registration, no wait phase); declare wait through the managed corecmd.New construction instead",
			name))
	}
	attachContractPayload(cmd, safety, decl, short, long)
}

// attachContractPayload is the managed registration behind AttachContract.
// Only New's construction (via embedContractDecl) may carry Contract.Wait:
// by the time it reaches here, validateWaitDecl has proved the declaration ⇄
// hook pairing, registerWaitFlags has bound --wait/--wait-timeout, and the
// dispatch pipeline owns the wait phase.
func attachContractPayload(cmd *cobra.Command, safety contract.SafetySpec, decl ContractDecl, short, long string) {
	if cmd == nil || decl.empty() {
		return
	}
	// short/long remain in the signature so call sites keep passing Cobra prose;
	// Catalog assembly (not this store) prefers Long for description and may
	// use Short only as a title fallback after declared Title.
	_, _ = short, long
	// Reuse NewCommand's completeness rules so bind-time attaches cannot ship
	// a partial declaration that would only fail in generated artifacts.
	validateContractDecl(Spec{Use: cmd.Name(), Safety: safety, Contract: decl})
	validateSafetySpec(Spec{Use: cmd.Name(), Safety: safety})

	payload := contract.ContractFinalPayload{
		Title:       strings.TrimSpace(decl.Title),
		Description: strings.TrimSpace(decl.Description),
		Safety:      schemaSafetyFromDecl(safety),
	}
	if n := len(decl.Positionals); n > 0 {
		payload.Positionals = append([]contract.RuntimeSchemaPositional(nil), decl.Positionals...)
	}
	if decl.DryRun != nil && strings.TrimSpace(decl.DryRun.PreviewKind) != "" {
		d := *decl.DryRun
		d.PreviewKind = strings.TrimSpace(d.PreviewKind)
		payload.DryRun = &d
	}
	if decl.Wait != nil && strings.TrimSpace(decl.Wait.Mode) != "" {
		// Wait reaches this store only through New's construction:
		// normalizeWaitDecl already canonicalized and validated the
		// declaration in place (invalid wait panics there), and
		// AttachContract rejects wait declarations outright. The store
		// deep-copies the terminal map on registration.
		payload.Wait = decl.Wait
	}
	if decl.Result != nil {
		result, err := contract.NormalizeResultSpec(decl.Result, decl.Identity.CanonicalPath)
		if err != nil {
			panic(fmt.Sprintf("command %q has invalid Contract.Result: %v", cmd.Name(), err))
		}
		payload.Result = result
	}
	if decl.Pagination != nil {
		pagination, err := contract.NormalizePaginationSpec(decl.Pagination, decl.Identity.CanonicalPath)
		if err != nil {
			panic(fmt.Sprintf("command %q has invalid Contract.Pagination: %v", cmd.Name(), err))
		}
		payload.Pagination = pagination
	}
	if decl.Interface != nil {
		iface := &contract.InterfaceSpec{
			Mode:         strings.TrimSpace(decl.Interface.Mode),
			Availability: strings.TrimSpace(decl.Interface.Availability),
			Reason:       strings.TrimSpace(decl.Interface.Reason),
		}
		if decl.Interface.Ref != nil {
			ref := *decl.Interface.Ref
			ref.ProductID = strings.TrimSpace(ref.ProductID)
			ref.RPCName = strings.TrimSpace(ref.RPCName)
			if ref.ProductID != "" || ref.RPCName != "" {
				iface.Ref = &ref
			}
		}
		if iface.Mode != "" || iface.Ref != nil || iface.Availability != "" || iface.Reason != "" {
			payload.Interface = iface
		}
	}
	if sel := decl.Selection; strings.TrimSpace(sel.AgentSummary) != "" || len(sel.UseWhen) > 0 ||
		len(sel.AvoidWhen) > 0 || len(sel.Examples) > 0 || len(sel.Prerequisites) > 0 ||
		len(sel.Tips) > 0 || len(sel.WorkflowRefs) > 0 {
		copied := sel
		copied.AgentSummary = strings.TrimSpace(sel.AgentSummary)
		copied.AgentSummarySource = "corecmd.ContractDecl"
		copied.SourceRefs = []string{"corecmd.ContractDecl"}
		copied.MetadataSource = "corecmd.contract"
		copied.Reviewed = nil
		// Match the product path: trim-free, deduped selection lists so leaf
		// and product pass-throughs never diverge.
		copied = copied.Normalized()
		payload.Selection = &copied
	}
	if id := decl.Identity; strings.TrimSpace(id.ProductID) != "" || strings.TrimSpace(id.Name) != "" ||
		strings.TrimSpace(id.CanonicalPath) != "" || strings.TrimSpace(id.CLIPath) != "" ||
		strings.TrimSpace(id.PrimaryCLIPath) != "" {
		copied := id
		copied.ProductID = strings.TrimSpace(id.ProductID)
		copied.SourceProductID = strings.TrimSpace(id.SourceProductID)
		copied.Name = strings.TrimSpace(id.Name)
		copied.Path = strings.TrimSpace(id.Path)
		copied.CLIName = strings.TrimSpace(id.CLIName)
		copied.CanonicalPath = strings.TrimSpace(id.CanonicalPath)
		copied.CLIPath = strings.TrimSpace(id.CLIPath)
		copied.PrimaryCLIPath = strings.TrimSpace(id.PrimaryCLIPath)
		if copied.CLIPath == "" {
			copied.CLIPath = copied.PrimaryCLIPath
		}
		if copied.PrimaryCLIPath == "" {
			copied.PrimaryCLIPath = copied.CLIPath
		}
		copied.Group = strings.TrimSpace(id.Group)
		copied.Source = strings.TrimSpace(id.Source)
		if len(id.Aliases) > 0 {
			copied.Aliases = make([]string, 0, len(id.Aliases))
			for _, alias := range id.Aliases {
				copied.Aliases = append(copied.Aliases, strings.TrimSpace(alias))
			}
		}
		payload.Identity = &copied
	}
	if len(decl.Parameters) > 0 {
		payload.Parameters = append([]contract.ParamDecl(nil), decl.Parameters...)
		for index := range payload.Parameters {
			payload.Parameters[index].Enum = append([]string(nil), decl.Parameters[index].Enum...)
			payload.Parameters[index].AnyOf = append([]contract.FormatAlternative(nil), decl.Parameters[index].AnyOf...)
			if decl.Parameters[index].Required != nil {
				required := *decl.Parameters[index].Required
				payload.Parameters[index].Required = &required
			}
		}
	}
	contractfinal.RegisterOwnedRuntimeContractFinal(cmd, payload)
}

// schemaSafetyFromDecl copies the single command SafetySpec into the final
// Schema payload. The zero value keeps the historical read-only default.
func schemaSafetyFromDecl(safety contract.SafetySpec) *contract.SafetySpec {
	out := effectiveSafetySpec(safety)
	out.EffectSource = "corecmd.contract"
	return &out
}

func effectiveSafetySpec(safety contract.SafetySpec) contract.SafetySpec {
	out := contract.SafetySpec{
		Effect:       strings.TrimSpace(safety.Effect),
		Risk:         strings.TrimSpace(safety.Risk),
		Confirmation: strings.TrimSpace(safety.Confirmation),
		Idempotency:  strings.TrimSpace(safety.Idempotency),
	}
	if out.Effect == "" && out.Risk == "" && out.Confirmation == "" && out.Idempotency == "" {
		out.Effect = "read"
		out.Risk = "low"
		out.Confirmation = "not_required"
		out.Idempotency = "idempotent"
	}
	return out
}

func flagKindSchemaType(kind FlagKind) string {
	switch kind {
	case KindInt:
		return "integer"
	case KindBool:
		return "boolean"
	case KindStringSlice:
		return "array"
	default:
		return "string"
	}
}

// AnnotateConstraints records executable relationship constraints for Schema
// assembly: exactly_one decomposes into require_one_of + mutually_exclusive
// (matching the handwritten commands' use of AnnotateRuntimeConstraints).
//
// When a group still has hidden siblings, the full declared flag list is
// retained here (not collapsed to a single visible "required").
// ValidateConstraints accepts any member of the declared group — including
// hidden — so marking the sole visible flag required would falsely claim
// declare ≡ execute. Final Schema assembly separately canonicalizes reviewed
// aliases and projects this executable contract onto published inputs.
func AnnotateConstraints(cmd *cobra.Command, constraints []Constraint) {
	var projected runtimeannotate.RuntimeSchemaConstraints
	var required []string
	for _, constraint := range constraints {
		visible := make([]string, 0, len(constraint.Flags))
		for _, name := range constraint.Flags {
			flag := cmd.Flags().Lookup(name)
			if flag != nil && !flag.Hidden {
				visible = append(visible, name)
			}
		}
		flags := visible
		if len(visible) < len(constraint.Flags) {
			flags = append([]string(nil), constraint.Flags...)
		}
		switch constraint.Kind {
		case AtLeastOne:
			if len(flags) == 1 {
				required = append(required, flags[0])
			} else if len(flags) > 1 {
				projected.RequireOneOf = append(projected.RequireOneOf, flags)
			}
		case ExactlyOne:
			if len(flags) == 1 {
				required = append(required, flags[0])
			} else if len(flags) > 1 {
				projected.RequireOneOf = append(projected.RequireOneOf, flags)
				projected.MutuallyExclusive = append(projected.MutuallyExclusive, flags)
			}
		case MutuallyExclusive:
			if len(flags) > 1 {
				projected.MutuallyExclusive = append(projected.MutuallyExclusive, flags)
			}
		}
	}
	runtimeannotate.AnnotateRuntimeRequiredFlags(cmd, required...)
	runtimeannotate.AnnotateRuntimeConstraints(cmd, projected)
}

// ConstraintHelp renders the --help "参数约束" section, matching the shortcut
// leaf help shape; returns "" when there are no constraints.
func ConstraintHelp(constraints []Constraint) string {
	if len(constraints) == 0 {
		return ""
	}
	lines := make([]string, 0, len(constraints))
	for _, constraint := range constraints {
		text := strings.TrimSpace(constraint.Description)
		if text == "" {
			switch constraint.Kind {
			case AtLeastOne:
				text = fmt.Sprintf("%s 至少指定一个", dashed(constraint.Flags))
			case ExactlyOne:
				text = fmt.Sprintf("%s 必须且只能指定一个", dashed(constraint.Flags))
			case MutuallyExclusive:
				text = fmt.Sprintf("%s 互斥，最多指定一个", dashed(constraint.Flags))
			}
		}
		lines = append(lines, "  - "+text)
	}
	return "\n\n参数约束：\n" + strings.Join(lines, "\n")
}

func dashed(flags []string) string {
	out := make([]string, len(flags))
	for i, f := range flags {
		out[i] = "--" + f
	}
	return strings.Join(out, "、")
}

func sliceHasValue(values []string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

func requestEnvValue(cmd *cobra.Command, key string) string {
	value, _ := execctx.LookupEnv(cmd.Context(), key)
	return value
}
