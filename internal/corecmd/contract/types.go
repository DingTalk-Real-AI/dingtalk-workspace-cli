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

package contract

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ToolIdentitySpec contains only command identity. It is intentionally
// separate from interface identity: an executable Cobra leaf and an RPC are
// related by InterfaceSpec, but are not interchangeable sources of truth.
type ToolIdentitySpec struct {
	ProductID       string
	SourceProductID string
	Name            string
	CLIName         string
	CanonicalPath   string
	Path            string
	CLIPath         string
	PrimaryCLIPath  string
	Group           string
	Aliases         []string
	IsAlias         bool
	Source          string
}

// RuntimeSchemaPositional describes one ordered CLI argument. Name is also
// used by RuntimeSchemaConstraints when a one-of group mixes flags and args.
type RuntimeSchemaPositional struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required"`
	Variadic    bool   `json:"variadic,omitempty"`
	Index       int    `json:"index"`
}

// DryRunSpec is a positive capability declaration. A nil ToolSpec.DryRun
// means the command has not declared reviewed --dry-run support; the Schema
// does not publish a negative or inferred capability in that case.
//
// The whole object is one atomic contract field. Runtime execution remains
// owned by the command runner; Schema only projects the reviewed capability.
type DryRunSpec struct {
	PreviewKind      string `json:"preview_kind"`
	RemoteReads      bool   `json:"remote_reads,omitempty"`
	Coverage         string `json:"coverage,omitempty"`
	LocalSideEffects *bool  `json:"local_side_effects,omitempty"`
	// Previously published dry_run objects are atomic for compatibility.
	// Keep their original wire value and expose the grade alongside it.
	SeparateCoverage bool `json:"-"`
}

const (
	DryRunTransportBarrier = "transport_barrier"
	DryRunCommandReviewed  = "command_reviewed"
)

// CoveredPreview is for reviewed paths that cannot perform local writes.
// The owning dispatch adapter selects coverage, never the safety risk level.
func CoveredPreview(kind, coverage string, remoteReads bool) *DryRunSpec {
	return &DryRunSpec{PreviewKind: kind, Coverage: coverage, RemoteReads: remoteReads, LocalSideEffects: new(false)}
}

// WithLegacyShape grades a previously published atomic dry_run declaration.
func (d DryRunSpec) WithLegacyShape() *DryRunSpec {
	d.SeparateCoverage = true
	return &d
}

// MarshalJSON keeps the prior sparse wire shape for ungraded previews. A
// graded preview must distinguish "no remote reads" from "unknown".
func (d DryRunSpec) MarshalJSON() ([]byte, error) {
	type wire DryRunSpec
	if d.Coverage == "" {
		return json.Marshal(wire(d))
	}
	return json.Marshal(struct {
		wire
		Reads bool `json:"remote_reads"`
	}{wire(d), d.RemoteReads})
}

func (d DryRunSpec) Clone() DryRunSpec {
	d.LocalSideEffects = copyScalar(d.LocalSideEffects)
	return d
}

// Wait modes. Poll executes the leaf's WaitPoll hook on a cadence. Event
// consumes the leaf's WaitEvents push stream and correlates events to the
// accepted resource. Auto prefers the event stream and falls back to polling
// when the stream ends before a terminal status.
const (
	WaitModePoll  = "poll"
	WaitModeEvent = "event"
	WaitModeAuto  = "auto"
)

// WaitSpec is a positive capability declaration for terminal-state waiting
// (approval flows, async exports, batch jobs). A nil ToolSpec.Wait means the
// command has not declared reviewed --wait support; the flag is not
// registered and the Schema does not publish the capability.
//
// Like DryRunSpec, the object is one atomic contract field: Schema only
// projects the reviewed capability; runtime execution stays owned by the
// command runner through the leaf's WaitPoll / WaitEvents hooks. PollCommand
// names the read command that observes status — it is a declared,
// catalog-visible fact (the same command an agent would poll manually), not
// a framework-owned invocation: how one poll or event subscription executes
// is decided by the leaf.
type WaitSpec struct {
	Mode          string                   `json:"mode"`
	PollCommand   string                   `json:"poll_command,omitempty"`
	StatusQuery   string                   `json:"status_query"`
	Terminal      map[string]ResultOutcome `json:"terminal"`
	PendingValues []string                 `json:"pending_values,omitempty"`
	// EventKey is the push channel key the WaitEvents hook subscribes to
	// (event/auto modes). Declared for the catalog; the transport stays
	// leaf-owned.
	EventKey string `json:"event_key,omitempty"`
	// MatchField is the event-document path holding the resource identifier
	// (event/auto modes); its value must equal the ResourceQuery resolution
	// of the accepted result.
	MatchField string `json:"match_field,omitempty"`
	// ResourceQuery is the dotted path into the accepted result data that
	// yields the resource identifier correlated against MatchField
	// (event/auto modes).
	ResourceQuery string `json:"resource_query,omitempty"`
	// DefaultTimeoutSecs is the reviewed default for --wait-timeout. Zero
	// means the framework default (300s); the user flag always wins.
	DefaultTimeoutSecs int `json:"default_timeout_secs"`
}

// Validate checks mode requirements and the terminal/pending status maps.
// Unknown terminal outcomes, unknown modes, and mode/body mismatches fail at
// declaration so a malformed wait capability cannot reach the wire.
// Validation delegates to NormalizeWaitSpec so the acceptance rules can never
// drift from the normalization the wire and the runtime wait engine share.
func (w WaitSpec) Validate(canonical string) error {
	_, err := NormalizeWaitSpec(&w, canonical)
	return err
}

// NormalizeWaitSpec returns a validated, canonical, defensively copied wait
// contract. It is shared by declaration (corecmd.New / AttachContract),
// ToolSpec, and snapshot paths, mirroring NormalizeResultSpec. Status values
// are trimmed into their wire form: the wait engine compares backend
// statuses verbatim against these tables, so a padded declaration
// (" processing ") would publish a Schema that its own runtime treats as an
// unknown status. Values collapsing onto one value after trimming (duplicate
// pending values, duplicate terminal keys, terminal/pending conflicts) are
// rejected instead of silently merged.
func NormalizeWaitSpec(in *WaitSpec, canonical string) (*WaitSpec, error) {
	if in == nil {
		return nil, nil
	}
	canonical = defaultString(strings.TrimSpace(canonical), "<unknown>")
	out := &WaitSpec{
		Mode:               strings.TrimSpace(in.Mode),
		PollCommand:        strings.TrimSpace(in.PollCommand),
		StatusQuery:        strings.TrimSpace(in.StatusQuery),
		EventKey:           strings.TrimSpace(in.EventKey),
		MatchField:         strings.TrimSpace(in.MatchField),
		ResourceQuery:      strings.TrimSpace(in.ResourceQuery),
		DefaultTimeoutSecs: in.DefaultTimeoutSecs,
	}
	if out.Mode == "" {
		return nil, fmt.Errorf("schema tool %s wait has no mode", canonical)
	}
	switch out.Mode {
	case WaitModePoll, WaitModeEvent, WaitModeAuto:
	default:
		return nil, fmt.Errorf("schema tool %s wait has unknown mode %q", canonical, out.Mode)
	}
	needsPoll := out.Mode == WaitModePoll || out.Mode == WaitModeAuto
	if needsPoll && out.PollCommand == "" {
		return nil, fmt.Errorf("schema tool %s wait mode %s requires poll_command", canonical, out.Mode)
	}
	needsEvent := out.Mode == WaitModeEvent || out.Mode == WaitModeAuto
	if needsEvent {
		if out.EventKey == "" {
			return nil, fmt.Errorf("schema tool %s wait mode %s requires event_key", canonical, out.Mode)
		}
		if out.MatchField == "" {
			return nil, fmt.Errorf("schema tool %s wait mode %s requires match_field", canonical, out.Mode)
		}
		if out.ResourceQuery == "" {
			return nil, fmt.Errorf("schema tool %s wait mode %s requires resource_query", canonical, out.Mode)
		}
	}
	if out.StatusQuery == "" {
		return nil, fmt.Errorf("schema tool %s wait mode %s requires status_query", canonical, out.Mode)
	}
	if len(in.Terminal) == 0 {
		return nil, fmt.Errorf("schema tool %s wait has no terminal states", canonical)
	}
	out.Terminal = make(map[string]ResultOutcome, len(in.Terminal))
	for status, outcome := range in.Terminal {
		status = strings.TrimSpace(status)
		if status == "" {
			return nil, fmt.Errorf("schema tool %s wait has a blank terminal status", canonical)
		}
		if _, dup := out.Terminal[status]; dup {
			return nil, fmt.Errorf("schema tool %s wait has duplicate terminal status %q", canonical, status)
		}
		// Terminal states must close into success or failure. Pending and
		// partial are not wait outcomes: pending is expressed through
		// timeout, and partial requires the typed multi-status payload only
		// the leaf can construct.
		if outcome != ResultOutcomeSuccess && outcome != ResultOutcomeFailure {
			return nil, fmt.Errorf(
				"schema tool %s wait terminal status %q must map to success or failure, got %q",
				canonical, status, outcome)
		}
		out.Terminal[status] = outcome
	}
	seenPending := make(map[string]bool, len(in.PendingValues))
	for _, value := range in.PendingValues {
		value = strings.TrimSpace(value)
		if value == "" {
			return nil, fmt.Errorf("schema tool %s wait has a blank pending value", canonical)
		}
		if _, conflict := out.Terminal[value]; conflict {
			return nil, fmt.Errorf("schema tool %s wait status %q is both terminal and pending", canonical, value)
		}
		if seenPending[value] {
			return nil, fmt.Errorf("schema tool %s wait has duplicate pending value %q", canonical, value)
		}
		seenPending[value] = true
		out.PendingValues = append(out.PendingValues, value)
	}
	if in.DefaultTimeoutSecs < 0 {
		return nil, fmt.Errorf("schema tool %s wait default_timeout_secs must be >= 0", canonical)
	}
	return out, nil
}

// ResultOutcome is one closed unified-output envelope outcome.
type ResultOutcome string

const (
	ResultOutcomeSuccess        ResultOutcome = "success"
	ResultOutcomePending        ResultOutcome = "pending"
	ResultOutcomePartialFailure ResultOutcome = "partial_failure"
	ResultOutcomeFailure        ResultOutcome = "failure"
)

var canonicalResultOutcomes = [...]ResultOutcome{
	ResultOutcomeSuccess,
	ResultOutcomePending,
	ResultOutcomePartialFailure,
	ResultOutcomeFailure,
}

const (
	PaginationKindCursor    = "cursor"
	PaginationMetaPath      = "meta.pagination"
	PaginationExhaustedPath = "meta.pagination.endpoint_exhausted"
	PaginationNextTokenPath = "meta.pagination.next_token"
)

// PaginationSpec declares pagination paths relative to the whole response.
// Legacy responses may omit the field at CompletePath. Absence does not mean
// false. Interpret hasMore in the context of the requested paging mode.
type PaginationSpec struct {
	Kind                  string          `json:"kind"`
	CursorParameter       string          `json:"cursor_parameter"`
	MetaPath              string          `json:"meta_path"`
	EndpointExhaustedPath string          `json:"endpoint_exhausted_path,omitempty"`
	NextTokenPath         string          `json:"next_token_path"`
	PageSize              *IntBoundsSpec  `json:"page_size,omitempty"`
	AutoPage              *AutoPageBounds `json:"auto_page,omitempty"`
	CompletePath          string          `json:"complete_path,omitempty"`
}

// ResultCollectionSpec.Path is relative to the entire JSON response.
// A collection at the data root uses "data", or "$" for a legacy response
// whose data is the response itself.
type ResultCollectionSpec struct {
	Path string `json:"path"`
}

// ResultSpec is the reviewed return-value contract for one command and is
// projected unchanged into both full-leaf and compact-leaf Schema. Outcomes
// and DataSchema are required. SensitivePaths are relative to the data value,
// while Collections use response-relative paths.
type ResultSpec struct {
	Outcomes       []ResultOutcome        `json:"outcomes"`
	DataSchema     json.RawMessage        `json:"data_schema"`
	EnvelopeShape  string                 `json:"envelope_shape,omitempty"`
	DataRootPath   string                 `json:"data_root_path,omitempty"`
	Collections    []ResultCollectionSpec `json:"collections,omitempty"`
	SensitivePaths []string               `json:"sensitive_paths,omitempty"`
}

// NormalizeResultSpec returns a validated, canonical, defensively copied
// result contract. It is shared by declaration, ToolSpec, and snapshot paths.
func NormalizeResultSpec(in *ResultSpec, canonical string) (*ResultSpec, error) {
	if in == nil {
		return nil, nil
	}
	canonical = defaultString(strings.TrimSpace(canonical), "<unknown>")
	out := &ResultSpec{EnvelopeShape: in.EnvelopeShape, DataRootPath: in.DataRootPath}
	switch in.EnvelopeShape {
	case "":
		if in.DataRootPath != "" || len(in.Collections) > 0 {
			return nil, fmt.Errorf("schema tool %s result paths require an envelope", canonical)
		}
	case "unified", "legacy":
		if in.DataRootPath != "data" && (in.EnvelopeShape != "legacy" || in.DataRootPath != "$") {
			return nil, fmt.Errorf("schema tool %s invalid data root %q for %s", canonical, in.DataRootPath, in.EnvelopeShape)
		}
	default:
		return nil, fmt.Errorf("schema tool %s invalid envelope %q", canonical, in.EnvelopeShape)
	}
	collections := map[string]bool{}
	for _, c := range in.Collections {
		validPath := c.Path == in.DataRootPath || (validateResultPath(c.Path) == nil &&
			(in.DataRootPath == "$" || strings.HasPrefix(c.Path, "data.")))
		if !validPath || collections[c.Path] {
			return nil, fmt.Errorf("schema tool %s invalid or duplicate collection %q", canonical, c.Path)
		}
		collections[c.Path] = true
		out.Collections = append(out.Collections, c)
	}
	seenOutcomes := make(map[ResultOutcome]bool, len(in.Outcomes))
	for _, outcome := range in.Outcomes {
		outcome = ResultOutcome(strings.TrimSpace(string(outcome)))
		valid := false
		for _, allowed := range canonicalResultOutcomes {
			if outcome == allowed {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("schema tool %s result has unknown outcome %q", canonical, outcome)
		}
		if seenOutcomes[outcome] {
			return nil, fmt.Errorf("schema tool %s result has duplicate outcome %q", canonical, outcome)
		}
		seenOutcomes[outcome] = true
	}
	if len(seenOutcomes) == 0 {
		return nil, fmt.Errorf("schema tool %s result has no outcomes", canonical)
	}
	for _, outcome := range canonicalResultOutcomes {
		if seenOutcomes[outcome] {
			out.Outcomes = append(out.Outcomes, outcome)
		}
	}
	var err error
	out.DataSchema, err = canonicalJSONObject(in.DataSchema)
	if err != nil {
		return nil, fmt.Errorf("schema tool %s result data_schema: %w", canonical, err)
	}
	if err := validateResultSchemaDescriptions(out.DataSchema, "data_schema"); err != nil {
		return nil, fmt.Errorf("schema tool %s result %w", canonical, err)
	}
	seenPaths := make(map[string]bool, len(in.SensitivePaths))
	for _, path := range in.SensitivePaths {
		path = strings.TrimSpace(path)
		if err := validateResultPath(path); err != nil {
			return nil, fmt.Errorf("schema tool %s result sensitive path: %w", canonical, err)
		}
		if seenPaths[path] {
			return nil, fmt.Errorf("schema tool %s result has duplicate sensitive path %q", canonical, path)
		}
		seenPaths[path] = true
		out.SensitivePaths = append(out.SensitivePaths, path)
	}
	sort.Strings(out.SensitivePaths)
	if len(out.SensitivePaths) == 0 {
		out.SensitivePaths = nil
	}
	return out, nil
}

// NormalizePaginationSpec validates the command-specific input parameter and
// fills the framework-owned public meta paths.
func NormalizePaginationSpec(in *PaginationSpec, canonical string) (*PaginationSpec, error) {
	if in == nil {
		return nil, nil
	}
	canonical = defaultString(strings.TrimSpace(canonical), "<unknown>")
	kind := strings.TrimSpace(in.Kind)
	if kind != PaginationKindCursor {
		return nil, fmt.Errorf("schema tool %s pagination has unsupported kind %q", canonical, kind)
	}
	cursorParameter := strings.TrimSpace(strings.TrimPrefix(in.CursorParameter, "--"))
	if cursorParameter == "" || strings.Contains(cursorParameter, ".") {
		return nil, fmt.Errorf("schema tool %s pagination cursor_parameter must name one CLI flag", canonical)
	}
	out := in.Clone()
	out.Kind, out.CursorParameter = kind, cursorParameter
	if a := out.AutoPage; !out.PageSize.valid(1) || a != nil && (a.EnableParameter == "" || !a.PageLimit.valid(1) || !a.MaxItems.valid(0) || a.PageLimit != nil && a.PageLimitParameter == "" || a.MaxItems != nil && a.MaxItemsParameter == "") {
		return nil, fmt.Errorf("schema tool %s invalid pagination bounds", canonical)
	}
	if out.CompletePath != "" && validateResultPath(out.CompletePath) != nil {
		return nil, fmt.Errorf("schema tool %s invalid pagination complete_path", canonical)
	}
	// Legacy readers expose continuation directly on the root or data object.
	// They have no unified endpoint_exhausted bit. Never synthesize one.
	if out.MetaPath == "$" || out.MetaPath == "data" {
		prefix := ""
		if out.MetaPath == "data" {
			prefix = "data."
		}
		if out.EndpointExhaustedPath != "" || out.CompletePath != prefix+"complete" || validateResultPath(out.NextTokenPath) != nil || !strings.HasPrefix(out.NextTokenPath, prefix) {
			return nil, fmt.Errorf("schema tool %s inconsistent legacy pagination paths", canonical)
		}
		return out, nil
	}
	provided := []struct{ name, got, want string }{
		{"meta_path", strings.TrimSpace(in.MetaPath), PaginationMetaPath},
		{"endpoint_exhausted_path", strings.TrimSpace(in.EndpointExhaustedPath), PaginationExhaustedPath},
		{"next_token_path", strings.TrimSpace(in.NextTokenPath), PaginationNextTokenPath},
	}
	for _, field := range provided {
		if field.got != "" && field.got != field.want {
			return nil, fmt.Errorf("schema tool %s pagination %s is framework-owned and must be %q", canonical, field.name, field.want)
		}
	}
	out.MetaPath = PaginationMetaPath
	out.EndpointExhaustedPath = PaginationExhaustedPath
	out.NextTokenPath = PaginationNextTokenPath
	return out, nil
}

func canonicalJSONObject(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("must be one JSON object")
	}
	var object map[string]json.RawMessage
	// The entire input is already buffered. Unmarshal rejects trailing values
	// without a streaming decoder and its extra read buffer. RawMessage keeps
	// nested number tokens and field order unchanged.
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, fmt.Errorf("must be one JSON object")
	}
	canonical, _ := json.Marshal(object) // decoded RawMessages are always marshalable
	return json.RawMessage(canonical), nil
}

// validateResultSchemaDescriptions keeps the Agent-facing return contract
// self-explanatory. Every named property needs a description; nested object
// properties and array items are checked recursively. The root schema and
// anonymous composition branches do not need descriptions because they are
// not field names an Agent must interpret.
func validateResultSchemaDescriptions(raw json.RawMessage, location string) error {
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return fmt.Errorf("%s must be one JSON Schema object", location)
	}
	return validateResultSchemaNode(schema, location)
}

func validateResultSchemaNode(schema map[string]any, location string) error {
	if rawProperties, exists := schema["properties"]; exists {
		properties, ok := rawProperties.(map[string]any)
		if !ok {
			return fmt.Errorf("%s.properties must be an object", location)
		}
		for name, rawProperty := range properties {
			property, ok := rawProperty.(map[string]any)
			if !ok {
				return fmt.Errorf("%s.properties.%s must be a JSON Schema object", location, name)
			}
			description, _ := property["description"].(string)
			if strings.TrimSpace(description) == "" {
				return fmt.Errorf("%s.properties.%s requires description", location, name)
			}
			if err := validateResultSchemaNode(property, location+".properties."+name); err != nil {
				return err
			}
		}
	}
	if rawItems, exists := schema["items"]; exists {
		items, ok := rawItems.(map[string]any)
		if !ok {
			return fmt.Errorf("%s.items must be a JSON Schema object", location)
		}
		if err := validateResultSchemaNode(items, location+".items"); err != nil {
			return err
		}
	}
	for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
		rawBranches, exists := schema[keyword]
		if !exists {
			continue
		}
		branches, ok := rawBranches.([]any)
		if !ok {
			return fmt.Errorf("%s.%s must be an array", location, keyword)
		}
		for index, rawBranch := range branches {
			branch, ok := rawBranch.(map[string]any)
			if !ok {
				return fmt.Errorf("%s.%s[%d] must be a JSON Schema object", location, keyword, index)
			}
			if err := validateResultSchemaNode(branch, fmt.Sprintf("%s.%s[%d]", location, keyword, index)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateResultPath(path string) error {
	if path == "" || strings.HasPrefix(path, ".") || strings.HasSuffix(path, ".") || strings.Contains(path, "..") {
		return fmt.Errorf("path %q is not a relative data path", path)
	}
	for _, segment := range strings.Split(path, ".") {
		for i, r := range segment {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && (r == '-' || (r >= '0' && r <= '9')))) {
				return fmt.Errorf("path %q contains unsafe segment %q", path, segment)
			}
		}
	}
	return nil
}

const (
	DryRunPreviewInvocation = "invocation"
	DryRunPreviewRequest    = "request"
	DryRunPreviewPlan       = "plan"
	DryRunPreviewDiff       = "diff"
)

// Validate checks preview_kind against the closed reviewed set.
func (d DryRunSpec) Validate(canonical string) error {
	canonical = defaultString(strings.TrimSpace(canonical), "<unknown>")
	if d.LocalSideEffects != nil && *d.LocalSideEffects || d.Coverage != "" && d.LocalSideEffects == nil {
		return fmt.Errorf("schema tool %s covered dry_run must guarantee local_side_effects=false", canonical)
	}
	if d.SeparateCoverage && d.Coverage == "" || d.Coverage != "" && d.Coverage != DryRunCommandReviewed && (d.Coverage != DryRunTransportBarrier || d.RemoteReads) {
		return fmt.Errorf("schema tool %s invalid dry_run coverage %q or incompatible remote reads", canonical, d.Coverage)
	}
	switch strings.TrimSpace(d.PreviewKind) {
	case DryRunPreviewInvocation, DryRunPreviewRequest, DryRunPreviewPlan, DryRunPreviewDiff:
		return nil
	case "":
		return fmt.Errorf("schema tool %s dry_run has no preview_kind", canonical)
	default:
		return fmt.Errorf("schema tool %s dry_run has unknown preview_kind %q", canonical, d.PreviewKind)
	}
}

// SafetySpec is the resolved operation behavior. This model deliberately does
// not impose a value lattice: precedence policy belongs to the resolver, so a
// reviewed higher-priority source may intentionally raise or lower a value.
type SafetySpec struct {
	Effect       string
	EffectSource string
	Risk         string
	Confirmation string
	Idempotency  string
}

// InterfaceRefSpec identifies the backing operation, independently from the
// executable command identity.
type InterfaceRefSpec struct {
	ProductID string `json:"product_id"`
	RPCName   string `json:"rpc_name"`
}

// InterfaceSpec describes whether and how the Agent may invoke the backing
// interface.
type InterfaceSpec struct {
	Ref          *InterfaceRefSpec
	Mode         string
	Availability string
	Reason       string
}

const (
	InterfaceModeMCP       = "mcp"
	InterfaceModeLocal     = "local"
	InterfaceModeComposite = "composite"

	InterfaceAvailable   = "available"
	InterfaceUnavailable = "unavailable"
)

// AgentExecutable reports whether the final contract permits an Agent to
// invoke this command. Interface mode describes the implementation mechanism;
// availability is the independent execution gate.
func (i InterfaceSpec) AgentExecutable() bool {
	if strings.TrimSpace(i.Availability) != InterfaceAvailable {
		return false
	}
	switch strings.TrimSpace(i.Mode) {
	case InterfaceModeMCP:
		return i.Ref != nil
	case InterfaceModeLocal:
		return i.Ref == nil
	case InterfaceModeComposite:
		return i.Ref == nil && strings.TrimSpace(i.Reason) != ""
	default:
		return false
	}
}

// Validate enforces the final interface-disposition conflict matrix. It does
// not prove that an MCP ref exists in the pinned interface registry; that
// exact lookup is performed by validateSchemaRegistryInterfaces.
func (i InterfaceSpec) Validate(canonical string) error {
	canonical = defaultString(strings.TrimSpace(canonical), "<unknown>")
	mode := strings.TrimSpace(i.Mode)
	availability := strings.TrimSpace(i.Availability)
	reason := strings.TrimSpace(i.Reason)

	if mode == InterfaceUnavailable {
		return fmt.Errorf("schema tool %s uses legacy interface_mode=unavailable; migrate to interface_mode=mcp, local, or composite with availability=unavailable", canonical)
	}
	switch mode {
	case InterfaceModeMCP, InterfaceModeLocal, InterfaceModeComposite:
	case "":
		return fmt.Errorf("schema tool %s has no interface mode", canonical)
	default:
		return fmt.Errorf("schema tool %s has unknown interface mode %q", canonical, mode)
	}
	switch availability {
	case InterfaceAvailable:
	case InterfaceUnavailable:
		if i.Ref != nil {
			return fmt.Errorf("schema tool %s with unavailable interface must not declare interface_ref", canonical)
		}
		if reason == "" {
			return fmt.Errorf("schema tool %s with unavailable interface must declare interface_reason", canonical)
		}
		return nil
	case "":
		return fmt.Errorf("schema tool %s has no interface availability", canonical)
	default:
		return fmt.Errorf("schema tool %s has unknown interface availability %q", canonical, availability)
	}

	switch mode {
	case InterfaceModeMCP:
		if i.Ref == nil {
			return fmt.Errorf("schema tool %s with interface mode mcp has no interface_ref", canonical)
		}
	case InterfaceModeLocal:
		if i.Ref != nil {
			return fmt.Errorf("schema tool %s with interface mode local must not declare interface_ref", canonical)
		}
	case InterfaceModeComposite:
		if i.Ref != nil {
			return fmt.Errorf("schema tool %s with interface mode composite must not declare a single interface_ref", canonical)
		}
		if reason == "" {
			return fmt.Errorf("schema tool %s with interface mode composite must declare interface_reason", canonical)
		}
	}
	return nil
}

// SelectionSpec contains Agent command-selection guidance. Product specs use
// the common summary/use/avoid/source subset; tool specs may use every field.
type SelectionSpec struct {
	AgentSummary       string
	AgentSummarySource string
	UseWhen            []string
	AvoidWhen          []string
	Prerequisites      []string
	Tips               []string
	WorkflowRefs       []string
	Examples           []string
	// ExampleDispositions narrows an exact example with a reviewed local or
	// stateful precondition from dry-run execution to contract validation.
	// It does not change the command's declared DryRun capability.
	ExampleDispositions []ExampleDisposition
	// Reviewed is a legacy-path (hints/registry) marker only. The Contract
	// declaration path must not set it: declared selection is final by
	// construction, and assembly rejects a declared payload carrying it.
	Reviewed       *bool
	SourceRefs     []string
	MetadataSource string
}

// Normalized returns a copy with trimmed unique guidance arrays. Guidance and
// examples are ordered authoring content; determinism comes from sorted
// registry navigation, not from rewriting semantically meaningful arrays.
func (s SelectionSpec) Normalized() SelectionSpec {
	out := s
	out.UseWhen = stableUniqueStrings(s.UseWhen)
	out.AvoidWhen = stableUniqueStrings(s.AvoidWhen)
	out.Prerequisites = stableUniqueStrings(s.Prerequisites)
	out.Tips = stableUniqueStrings(s.Tips)
	out.WorkflowRefs = stableUniqueStrings(s.WorkflowRefs)
	out.Examples = stableUniqueStrings(s.Examples)
	out.ExampleDispositions = cloneExampleDispositions(s.ExampleDispositions)
	out.SourceRefs = sortedUniqueStrings(s.SourceRefs)
	return out
}

// ExampleDispositionMode controls how an already contract-validated example
// is exercised by the Agent example gate.
type ExampleDispositionMode string

const (
	ExampleDispositionModeContract     ExampleDispositionMode = "contract"
	ExampleDispositionModeDryRun       ExampleDispositionMode = "dry_run"
	ExampleDispositionModeContractOnly ExampleDispositionMode = "contract_only"
)

// ExampleDispositionReasonCode is the closed taxonomy for reviewed
// contract-only exceptions to an explicit dry-run capability.
type ExampleDispositionReasonCode string

const (
	ExampleDispositionReasonLocalState        ExampleDispositionReasonCode = "local_state"
	ExampleDispositionReasonStatefulPreflight ExampleDispositionReasonCode = "stateful_preflight"
)

// ExampleDisposition narrows one exact example to contract-only validation.
// Index is a pointer so a missing index cannot silently select example zero.
type ExampleDisposition struct {
	Index      *int                         `json:"index"`
	Mode       ExampleDispositionMode       `json:"mode"`
	ReasonCode ExampleDispositionReasonCode `json:"reason_code"`
	Reason     string                       `json:"reason"`
	Reviewed   bool                         `json:"reviewed"`
}

func cloneExampleDispositions(in []ExampleDisposition) []ExampleDisposition {
	if len(in) == 0 {
		return nil
	}
	out := append([]ExampleDisposition(nil), in...)
	for i := range out {
		if out[i].Index != nil {
			index := *out[i].Index
			out[i].Index = &index
		}
	}
	return out
}

// FormatAlternative is a JSON Schema anyOf string branch. Exactly one
// assertion is emitted. The parameter owns its type.
type FormatAlternative struct {
	Format  string `json:"format,omitempty"`
	Pattern string `json:"pattern,omitempty"`
}

// ParamDecl is one parameter-level Schema fact declared on a command. It is
// stored at DeclareLeafMetadata time and applied as annotations at assembly
// time, when all flags are guaranteed to exist on the fully-built command tree.
type ParamDecl struct {
	Name          string
	Property      string
	Required      *bool
	InterfaceType string
	Description   string
	RequiredWhen  string
	Enum          []string
	AnyOf         []FormatAlternative
}

func defaultString(value, fallback string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return fallback
}

func stableUniqueStrings(values []string) []string {
	if values == nil {
		return nil
	}
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func sortedUniqueStrings(values []string) []string {
	out := stableUniqueStrings(values)
	if out == nil {
		return nil
	}
	sort.Strings(out)
	return out
}
