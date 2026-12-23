package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/paging"
	"github.com/spf13/cobra"
)

const (
	defaultPagedCommandPageLimit = paging.DefaultPageLimit
	maxPagedCommandPageLimit     = 500
	defaultPagedCommandDelayMS   = int(paging.DefaultInterPageDelay / time.Millisecond)
)

type PagedCursorKind int

const (
	PagedCursorString PagedCursorKind = iota
	PagedCursorInt64
)

type PagedAggregationMode int

const (
	PagedAggregationArray PagedAggregationMode = iota
	PagedAggregationConversationMessages
)

type PagedMCPCommandConfig struct {
	ServerID          string
	ToolName          string
	ItemPath          string
	ItemIdentityPath  string
	CursorPath        string
	HasMorePath       string
	CursorArg         string
	PageSizeArg       string
	CursorKind        PagedCursorKind
	AggregationMode   PagedAggregationMode
	ChatMessageOutput bool
	BuildArgs         func(*cobra.Command) (map[string]any, error)
	Fallback          func(map[string]any) error
	// ParsePage lets a command normalize documented response variants into its
	// canonical ItemPath/CursorPath/HasMorePath before aggregation.
	ParsePage     func(string) (map[string]any, []any, any, bool, error)
	ProjectResult func(map[string]any) map[string]any
	// ResultProjection enriches the framework-only Result after the established
	// legacy projection. dual_validate shadows it without changing public bytes.
	ResultProjection func(map[string]any) map[string]any
}

type pagedCommandOptions struct {
	pageAll   bool
	pageLimit int
	maxItems  int
	delayMS   int
}

func AddPagedMCPFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("page-all", false, "自动按 nextCursor 翻页并返回 paging.complete、stopReason、warnings；未设置时保持单页调用")
	cmd.Flags().Int("page-limit", defaultPagedCommandPageLimit, "自动翻页最多请求页数（默认 50，范围 1-500；仅 --page-all 生效）")
	cmd.Flags().Int("max-items", 0, "自动翻页最多返回条数（默认 0 表示不限制；仅 --page-all 生效）")
	cmd.Flags().Int("page-delay", defaultPagedCommandDelayMS, "自动翻页每页之间等待毫秒数（默认 200；0 表示不等待；仅 --page-all 生效）")
}

func RunPagedMCPCommand(cmd *cobra.Command, cfg PagedMCPCommandConfig) error {
	args, err := cfg.BuildArgs(cmd)
	if err != nil {
		return err
	}
	opts, err := readPagedCommandOptions(cmd)
	if err != nil {
		return err
	}
	if deps.Caller.DryRun() {
		if err := validatePagedConfig(cfg); err != nil {
			return err
		}
		previewResult := output.Success(
			pagedCommandPreview(cfg, args, opts),
			output.WithDryRun(),
		)
		if output.UsesUnifiedResult(cmd) {
			return output.StoreResult(cmd.Context(), previewResult)
		}
		if output.CommandRollout(cmd) == output.RolloutDualValidate {
			if err := validateRuntimeResult(previewResult); err != nil {
				return err
			}
		}
		if !opts.pageAll {
			return cfg.Fallback(args)
		}
		return deps.Out.PrintJSON(pagedCommandPreview(cfg, args, opts))
	}
	if !opts.pageAll {
		return cfg.Fallback(args)
	}
	if err := validatePagedConfig(cfg); err != nil {
		return err
	}
	return runPagedMCPCommand(cmd, cfg, opts, args)
}

func pagedCommandPreview(cfg PagedMCPCommandConfig, args map[string]any, opts pagedCommandOptions) map[string]any {
	return map[string]any{
		"dry_run": true,
		"request": map[string]any{
			"server": cfg.ServerID,
			"name":   cfg.ToolName,
			"args":   args,
		},
		"paging": map[string]any{
			"pageAll":   opts.pageAll,
			"pageLimit": opts.pageLimit,
			"maxItems":  opts.maxItems,
			"pageDelay": opts.delayMS,
		},
	}
}

func readPagedCommandOptions(cmd *cobra.Command) (pagedCommandOptions, error) {
	pageAll, _ := cmd.Flags().GetBool("page-all")
	opts := pagedCommandOptions{pageAll: pageAll}
	if !pageAll {
		return opts, nil
	}
	opts.pageLimit, _ = cmd.Flags().GetInt("page-limit")
	if opts.pageLimit < 1 || opts.pageLimit > maxPagedCommandPageLimit {
		return opts, fmt.Errorf("--page-limit must be between 1 and 500")
	}
	opts.maxItems, _ = cmd.Flags().GetInt("max-items")
	if opts.maxItems < 0 {
		return opts, fmt.Errorf("--max-items must be greater than or equal to 0")
	}
	opts.delayMS, _ = cmd.Flags().GetInt("page-delay")
	if opts.delayMS < 0 {
		return opts, fmt.Errorf("--page-delay must be greater than or equal to 0")
	}
	return opts, nil
}

func validatePagedConfig(cfg PagedMCPCommandConfig) error {
	switch {
	case strings.TrimSpace(cfg.ServerID) == "":
		return fmt.Errorf("paged command server is required")
	case strings.TrimSpace(cfg.ToolName) == "":
		return fmt.Errorf("paged command tool is required")
	case strings.TrimSpace(cfg.ItemPath) == "":
		return fmt.Errorf("paged command item path is required")
	case strings.TrimSpace(cfg.CursorPath) == "":
		return fmt.Errorf("paged command cursor path is required")
	case strings.TrimSpace(cfg.HasMorePath) == "":
		return fmt.Errorf("paged command hasMore path is required")
	case strings.TrimSpace(cfg.CursorArg) == "":
		return fmt.Errorf("paged command cursor arg is required")
	case cfg.BuildArgs == nil || cfg.Fallback == nil:
		return fmt.Errorf("paged command callbacks are required")
	default:
		return nil
	}
}

func runPagedMCPCommand(cmd *cobra.Command, cfg PagedMCPCommandConfig, opts pagedCommandOptions, args map[string]any) error {
	operation := cfg.ServerID + "/" + cfg.ToolName
	items := newPagedCollection(cfg)
	var envelope map[string]any
	cursorArg := args[cfg.CursorArg]
	initialCursor := cursorValueKey(cursorArg, cfg.CursorKind)
	var cursorErr error
	result := paging.FetchAll(cmd.Context(), func(ctx context.Context, cursor string) (paging.Page, error) {
		if cursor != initialCursor {
			args[cfg.CursorArg] = cursorArg
		}
		if strings.TrimSpace(cfg.PageSizeArg) != "" {
			clampPagedCommandPageSize(args, cfg.PageSizeArg, opts.maxItems-items.Total())
		}
		text, err := callMCPToolReturnTextOnServer(ctx, cfg.ServerID, cfg.ToolName, args)
		if err != nil {
			return paging.Page{}, err
		}
		parse := cfg.ParsePage
		if parse == nil {
			parse = func(text string) (map[string]any, []any, any, bool, error) {
				return parsePagedCommandPage(text, cfg)
			}
		}
		parsed, pageItems, cursorValue, more, err := parse(text)
		if err != nil {
			// The response does not establish a trustworthy recovery cursor.
			return paging.Page{StopReason: paging.StopInvalidPagination}, err
		}
		if envelope == nil {
			envelope = parsed
		}
		before := items.Total()
		if err := items.Add(pageItems); err != nil {
			return paging.Page{StopReason: paging.StopBadItems}, err
		}
		page := paging.Page{RawCount: len(pageItems), Collected: items.Total() - before, Exhausted: !more}
		cursorArg = cursorValue
		if more {
			if cursorValueKey(cursorValue, cfg.CursorKind) == "" {
				page.StopReason = paging.StopMissingCursor
				cursorErr = errors.New("pagination response has no next cursor")
			} else {
				cursorArg, cursorErr = normalizeCursorArg(cursorValue, cfg.CursorKind)
				if cursorErr != nil {
					page.StopReason = paging.StopInvalidPagination
				} else {
					page.NextCursor = cursorValueKey(cursorArg, cfg.CursorKind)
				}
			}
		}
		return page, nil
	}, paging.Options{
		InitialCursor:  initialCursor,
		PageLimit:      opts.pageLimit,
		MaxItems:       opts.maxItems,
		InterPageDelay: time.Duration(opts.delayMS) * time.Millisecond,
	})

	if result.Err == nil {
		result.Err = cursorErr
	}
	failure := PagingError(result, operation)
	if envelope == nil {
		return PagedFailureForCommand(cmd, failure, nil)
	}
	if result.TruncatedWithinPage {
		items.Truncate(opts.maxItems)
	}
	if !result.Complete && result.LastCursor == "" {
		cursorArg = ""
	}
	legacy := buildPagedCommandResult(envelope, cfg, items, result, cursorArg, failure)
	projected := pagedCommandResultProjection(legacy, cfg)
	if failure != nil {
		return returnPagedCommandFailure(cmd, cfg, legacy, projected, result, failure)
	}
	return writePagedCommandResult(cmd, cfg, legacy, projected, result)
}

func parsePagedCommandPage(text string, cfg PagedMCPCommandConfig) (map[string]any, []any, any, bool, error) {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, nil, nil, false, fmt.Errorf("parse paged response JSON: %w", err)
	}
	rawHasMore, ok := getJSONPath(parsed, cfg.HasMorePath)
	if !ok {
		return nil, nil, nil, false, fmt.Errorf("paged response missing %s", cfg.HasMorePath)
	}
	hasMore, ok := rawHasMore.(bool)
	if !ok {
		return nil, nil, nil, false, fmt.Errorf("paged response %s must be boolean", cfg.HasMorePath)
	}
	rawItems, ok := getJSONPath(parsed, cfg.ItemPath)
	if !ok && cfg.AggregationMode == PagedAggregationConversationMessages && !hasMore {
		rawItems = []any{}
		ok = true
	}
	if !ok {
		return nil, nil, nil, false, fmt.Errorf("paged response missing %s", cfg.ItemPath)
	}
	items, ok := rawItems.([]any)
	if !ok {
		return nil, nil, nil, false, fmt.Errorf("paged response %s must be array", cfg.ItemPath)
	}
	nextCursor, ok := getJSONPath(parsed, cfg.CursorPath)
	if hasMore && !ok {
		return nil, nil, nil, false, fmt.Errorf("paged response missing %s", cfg.CursorPath)
	}
	return parsed, items, nextCursor, hasMore, nil
}

func returnPagedCommandFailure(cmd *cobra.Command, cfg PagedMCPCommandConfig, legacy, projected map[string]any, result paging.Result, cause error) error {
	terminalErr := cause
	if result.Pages > 0 {
		terminalErr = PagedFailureForCommand(cmd, cause, projected)
	}
	var raw apperrors.RawStderrError
	if !output.UsesUnifiedResult(cmd) && !errors.As(cause, &raw) {
		failedPage := result.FailurePage()
		fmt.Fprintf(cmd.ErrOrStderr(), "pagination stopped at page %d: %v\n", failedPage, cause)
		if output.CommandRollout(cmd) == output.RolloutDualValidate {
			terminalErr = NewIncompleteResultError(
				fmt.Sprintf("pagination stopped at page %d after retaining %d items", failedPage, result.Items),
				cause, result.HasMore,
				apperrors.WithOperation(cfg.ServerID+"/"+cfg.ToolName),
				apperrors.WithFailureStage("pagination"),
				apperrors.WithExecutionStarted(true),
				apperrors.WithReason("pagination_partial_failure"),
				apperrors.WithDetails(map[string]any{"partialResult": projected}),
			)
		}
	}
	return ReturnIncompleteResult(cmd, output.Success(projected), terminalErr, cause,
		func() error {
			if outputErr := writeLegacyPagedPayload(cmd, cfg, legacy, projected); outputErr != nil {
				return errors.Join(cause, outputErr)
			}
			return nil
		})
}

// NewIncompleteResultError adds retained business data to a stable outer
// failure subtype without flattening the downstream failure contract.
//
// fallbackRetryable is used only when the cause does not publish an explicit
// retry decision. A caller cancellation always wins and remains non-retryable.
// The outer opts own the operation, stage, reason and partialResult; retry
// timing and server diagnostics are copied from the cause.
func NewIncompleteResultError(message string, cause error, fallbackRetryable bool, opts ...apperrors.Option) error {
	// Permission receipts own exit 4. A structured API wrapper would override
	// that code and could incorrectly authorize a retry.
	if apperrors.ExitCode(cause) == ExitPermission {
		return cause
	}
	category := apperrors.CategoryAPI
	retryable := fallbackRetryable
	var causeOrigin string
	var typed *apperrors.Error
	if errors.As(cause, &typed) && typed != nil {
		category = typed.Category
		if typed.RetryableSet {
			retryable = typed.Retryable
		} else if typed.Category == apperrors.CategoryValidation ||
			typed.Category == apperrors.CategoryAuth ||
			typed.Category == apperrors.CategoryDiscovery {
			retryable = false
		}
		if typed.RetryAfterSeconds != nil {
			opts = append(opts, apperrors.WithRetryAfterSeconds(*typed.RetryAfterSeconds))
		}
		if typed.NextRetryAt != nil {
			opts = append(opts, apperrors.WithNextRetryAt(*typed.NextRetryAt))
		}
		if typed.ServerKey != "" {
			opts = append(opts, apperrors.WithServerKey(typed.ServerKey))
		}
		if typed.Origin != "" {
			causeOrigin = typed.Origin
		}
		if typed.RPCCode != 0 {
			opts = append(opts, apperrors.WithRPCCode(typed.RPCCode))
		}
		if len(typed.RPCData) > 0 {
			opts = append(opts, apperrors.WithRPCData(typed.RPCData))
		}
		if !typed.ServerDiag.IsEmpty() {
			opts = append(opts, apperrors.WithServerDiag(typed.ServerDiag))
		}
	}
	var legacy *CLIError
	if typed == nil && errors.As(cause, &legacy) {
		switch legacy.ExitCode() {
		case ExitAuth:
			category, retryable = apperrors.CategoryAuth, false
		case ExitValidation:
			category, retryable = apperrors.CategoryValidation, false
		case ExitInternal:
			category = apperrors.CategoryInternal
		}
	}
	// The wrapping operation owns origin. Preserve the cause origin only as a
	// fallback by applying it before the caller-provided options.
	if causeOrigin != "" {
		opts = append([]apperrors.Option{apperrors.WithOrigin(causeOrigin)}, opts...)
	}
	if errors.Is(cause, context.Canceled) {
		retryable = false
	}
	opts = append(opts, apperrors.WithRetryable(retryable))
	if cause != nil {
		opts = append(opts, apperrors.WithCause(cause))
	}

	switch category {
	case apperrors.CategoryAuth:
		return apperrors.NewAuth(message, opts...)
	case apperrors.CategoryValidation:
		return apperrors.NewValidation(message, opts...)
	case apperrors.CategoryDiscovery:
		return apperrors.NewDiscovery(message, opts...)
	case apperrors.CategoryInternal, apperrors.CategoryPartial:
		return apperrors.NewInternal(message, opts...)
	default:
		return apperrors.NewAPI(message, opts...)
	}
}

func writePagedCommandResult(cmd *cobra.Command, cfg PagedMCPCommandConfig, legacy, projected map[string]any, read paging.Result) error {
	result := output.Success(projected, output.WithMeta(PagingMeta(read)))
	if output.UsesUnifiedResult(cmd) {
		return output.StoreResult(cmd.Context(), result)
	}
	if output.CommandRollout(cmd) == output.RolloutDualValidate {
		if err := validateRuntimeResult(result); err != nil {
			return err
		}
	}
	return writeLegacyPagedPayload(cmd, cfg, legacy, projected)
}

func writeLegacyPagedPayload(cmd *cobra.Command, cfg PagedMCPCommandConfig, legacy, projected map[string]any) error {
	if cfg.ChatMessageOutput {
		switch resolveCommandFormat(cmd) {
		case output.FormatMarkdown, output.FormatNDJSONPage:
			return writeCommandPayload(cmd, projected)
		}
	}
	return deps.Out.PrintJSON(legacy)
}

func pagedCommandResultProjection(legacy map[string]any, cfg PagedMCPCommandConfig) map[string]any {
	if cfg.ResultProjection == nil {
		return legacy
	}
	copy := make(map[string]any, len(legacy))
	for key, value := range legacy {
		copy[key] = value
	}
	return cfg.ResultProjection(copy)
}

func clampPagedCommandPageSize(args map[string]any, name string, remaining int) {
	if args == nil || remaining <= 0 {
		return
	}
	value, ok := args[name]
	if !ok {
		return
	}
	switch typed := value.(type) {
	case int:
		if typed <= 0 || typed > remaining {
			args[name] = remaining
		}
	case int64:
		if typed <= 0 || typed > int64(remaining) {
			args[name] = int64(remaining)
		}
	case float64:
		if typed <= 0 || typed > float64(remaining) {
			args[name] = float64(remaining)
		}
	}
}

func buildPagedCommandResult(envelope map[string]any, cfg PagedMCPCommandConfig, items *pagedCollection, read paging.Result, lastCursor any, failure error) map[string]any {
	hasMore := read.HasMore || read.TruncatedWithinPage || failure != nil
	_ = setJSONPath(envelope, cfg.ItemPath, items.Values())
	_ = setJSONPath(envelope, cfg.HasMorePath, hasMore)
	_ = setJSONPath(envelope, cfg.CursorPath, lastCursor)
	state := map[string]any{
		"truncated":        !read.Complete,
		"hasMore":          hasMore,
		"sourceExhausted":  read.Complete,
		"requestSatisfied": failure == nil && (read.Complete || read.StopReason == paging.StopMaxItems),
		"lastCursor":       lastCursor,
		"pages":            read.Pages,
		"total":            items.Total(),
	}
	AddPagingOutcome(state, read)
	if failure != nil {
		state["partial"] = true
		state["failedPage"] = read.FailurePage()
		state["failedCursor"] = read.LastCursor
		state["pagesFetched"] = read.Pages
		state["itemsFetched"] = items.Total()
		state["error"] = failure.Error()
		state["resumeCursorReliable"] = read.HasMore
		state["hasMoreReliable"] = read.HasMore || read.StopReason == paging.StopCursorCycle
	}
	if read.TruncatedWithinPage {
		state["truncatedWithinPage"] = true
		state["resumeCursorReliable"] = false
	}
	envelope["paging"] = state
	if cfg.ProjectResult != nil {
		envelope = cfg.ProjectResult(envelope)
	}
	return envelope
}

func sleepPagedCommandDelay(ctx context.Context, delay time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-helperAfter(delay):
		return nil
	}
}

type pagedCollection struct {
	mode               PagedAggregationMode
	itemIdentityPath   string
	items              []any
	seenItemIdentities map[string]bool
	conversationIndex  map[string]int
	total              int
}

func newPagedCollection(cfg PagedMCPCommandConfig) *pagedCollection {
	return &pagedCollection{
		mode:               cfg.AggregationMode,
		itemIdentityPath:   strings.TrimSpace(cfg.ItemIdentityPath),
		seenItemIdentities: map[string]bool{},
		conversationIndex:  map[string]int{},
	}
}

func (c *pagedCollection) Add(items []any) error {
	if c.mode != PagedAggregationConversationMessages {
		for _, item := range items {
			if c.itemIdentityPath != "" {
				identity, err := pagedItemIdentity(item, c.itemIdentityPath)
				if err != nil {
					return err
				}
				if c.seenItemIdentities[identity] {
					continue
				}
				c.seenItemIdentities[identity] = true
			}
			c.items = append(c.items, item)
		}
		c.total = len(c.items)
		return nil
	}
	for _, item := range items {
		if err := c.addConversation(item); err != nil {
			return err
		}
	}
	return nil
}

func pagedItemIdentity(item any, path string) (string, error) {
	object, ok := item.(map[string]any)
	if !ok {
		return "", fmt.Errorf("paged response item must be object when identity path %s is configured", path)
	}
	value, ok := getJSONPath(object, path)
	if !ok {
		return "", fmt.Errorf("paged response item missing identity path %s", path)
	}
	identity := strings.TrimSpace(fmt.Sprint(value))
	if identity == "" || identity == "<nil>" {
		return "", fmt.Errorf("paged response item identity path %s must be non-empty", path)
	}
	return identity, nil
}

func (c *pagedCollection) Values() []any {
	if c.items == nil {
		return []any{}
	}
	return c.items
}

func (c *pagedCollection) Total() int {
	return c.total
}

func (c *pagedCollection) Truncate(maxItems int) bool {
	if maxItems <= 0 || c.total <= maxItems {
		return false
	}
	if c.mode != PagedAggregationConversationMessages {
		c.items = c.items[:maxItems]
		c.total = len(c.items)
		return true
	}
	c.truncateConversationMessages(maxItems)
	return true
}

func (c *pagedCollection) addConversation(item any) error {
	conversation, ok := item.(map[string]any)
	if !ok {
		return fmt.Errorf("paged response conversation item must be object")
	}
	key, _ := conversation["openConversationId"].(string)
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("paged response conversation item missing openConversationId")
	}
	messages, err := conversationMessages(conversation)
	if err != nil {
		return err
	}
	if idx, ok := c.conversationIndex[key]; ok {
		existing := c.items[idx].(map[string]any)
		existingMessages, err := conversationMessages(existing)
		if err != nil {
			return err
		}
		existing["messages"] = append(existingMessages, messages...)
		c.total += len(messages)
		return nil
	}
	c.conversationIndex[key] = len(c.items)
	c.items = append(c.items, conversation)
	c.total += len(messages)
	return nil
}

func (c *pagedCollection) truncateConversationMessages(maxItems int) {
	remaining := maxItems
	for i, item := range c.items {
		conversation := item.(map[string]any)
		messages, _ := conversationMessages(conversation)
		if remaining >= len(messages) {
			remaining -= len(messages)
			continue
		}
		if remaining == 0 {
			c.items = c.items[:i]
			c.total = maxItems
			return
		}
		conversation["messages"] = messages[:remaining]
		c.items = c.items[:i+1]
		c.total = maxItems
		return
	}
}

func conversationMessages(conversation map[string]any) ([]any, error) {
	raw, ok := conversation["messages"]
	if !ok {
		return []any{}, nil
	}
	messages, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("paged response conversation messages must be array")
	}
	return messages, nil
}

func getJSONPath(root map[string]any, path string) (any, bool) {
	var current any = root
	for _, part := range strings.Split(path, ".") {
		obj, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = obj[part]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func setJSONPath(root map[string]any, path string, value any) bool {
	parts := strings.Split(path, ".")
	current := root
	for _, part := range parts[:len(parts)-1] {
		next, ok := current[part].(map[string]any)
		if !ok {
			return false
		}
		current = next
	}
	current[parts[len(parts)-1]] = value
	return true
}

func cursorValueKey(value any, kind PagedCursorKind) string {
	switch kind {
	case PagedCursorInt64:
		switch v := value.(type) {
		case int64:
			return strconv.FormatInt(v, 10)
		case int:
			return strconv.Itoa(v)
		case float64:
			return strconv.FormatInt(int64(v), 10)
		case string:
			return strings.TrimSpace(v)
		default:
			return ""
		}
	default:
		if value == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

func normalizeCursorArg(value any, kind PagedCursorKind) (any, error) {
	if kind != PagedCursorInt64 {
		if value == nil {
			return "", nil
		}
		return fmt.Sprint(value), nil
	}
	switch v := value.(type) {
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case float64:
		converted := int64(v)
		if float64(converted) != v {
			return nil, fmt.Errorf("paged response cursor must be an integer, got %v", v)
		}
		return converted, nil
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err == nil {
			return parsed, nil
		}
		return nil, fmt.Errorf("paged response cursor must be a base-10 int64 string, got %q", v)
	}
	return nil, fmt.Errorf("paged response cursor must be int64-compatible, got %T", value)
}
