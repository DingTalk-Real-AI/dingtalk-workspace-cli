package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	// AitableExportGatewaySafeTimeoutMS bounds a single export_data RPC wait so
	// MCP (3s polling interval) completes at least one poll and exits ~6-7s,
	// staying safely below the MCP gateway's ~10s TIMEOUT_ERROR cutoff.
	AitableExportGatewaySafeTimeoutMS = 5000

	aitableExportDefaultOperationBudget = 45 * time.Second
	aitableExportHopHTTPBudget          = 15 * time.Second
	aitableExportMinRemainingForPoll    = 2 * time.Second
	aitableExportMinMCPTimeoutMS        = 200
)

var aitableExportNow = time.Now

// RunAitableExportData executes export_data with gateway-safe per-hop waits and
// bounded taskId continuation polling when --timeout-ms is not explicitly set.
func RunAitableExportData(cmd *cobra.Command, ctx context.Context, args map[string]any, explicitTimeoutMS bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if deps != nil && deps.Caller != nil && deps.Caller.DryRun() {
		previewArgs := cloneAitableExportArgs(args)
		if !explicitTimeoutMS {
			previewArgs["timeoutMs"] = AitableExportGatewaySafeTimeoutMS
		}
		return CallMCPToolOnServerContext(ctx, "aitable", "export_data", previewArgs)
	}
	if explicitTimeoutMS {
		callArgs := cloneAitableExportArgs(args)
		budget := aitableExportExplicitCallBudget(cmd, callArgs)
		callCtx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		text, err := callAitableExportHop(callCtx, callArgs)
		if err != nil {
			return err
		}
		return renderLegacyMCPText("export_data", text, false)
	}

	budget := aitableExportOperationBudget(cmd)
	opDeadline := aitableExportNow().Add(budget)
	currentArgs := cloneAitableExportArgs(args)
	currentArgs["timeoutMs"] = AitableExportGatewaySafeTimeoutMS

	var lastPendingText string
	for {
		remaining := opDeadline.Sub(aitableExportNow())
		if lastPendingText != "" && remaining < aitableExportMinRemainingForPoll {
			return renderLegacyMCPText("export_data", lastPendingText, false)
		}

		hopBudget := aitableExportHopHTTPBudget
		if remaining <= 0 {
			hopBudget = time.Millisecond
		} else if remaining < hopBudget {
			hopBudget = remaining
		}
		hopCtx, cancel := context.WithTimeout(ctx, hopBudget)
		text, err := callAitableExportHop(hopCtx, currentArgs)
		cancel()
		if err != nil {
			if lastPendingText != "" && ctx.Err() == nil && remaining <= aitableExportHopHTTPBudget && isAitableExportBudgetExpired(err, opDeadline) {
				return renderLegacyMCPText("export_data", lastPendingText, false)
			}
			return err
		}

		taskID, isPending := extractAitableExportPendingTaskID(text)
		if !isPending {
			return renderLegacyMCPText("export_data", text, false)
		}
		lastPendingText = text

		baseID, _ := currentArgs["baseId"].(string)
		nextTimeoutMS := aitableExportPollTimeoutMS(opDeadline.Sub(aitableExportNow()))
		currentArgs = map[string]any{
			"baseId":    baseID,
			"taskId":    taskID,
			"timeoutMs": nextTimeoutMS,
		}
	}
}

func callAitableExportHop(ctx context.Context, args map[string]any) (string, error) {
	result, err := callerForContext(ctx).CallTool(ctx, "aitable", "export_data", args)
	return parseMCPToolTextResult("aitable", "export_data", result, err)
}

func cloneAitableExportArgs(args map[string]any) map[string]any {
	cloned := make(map[string]any, len(args)+1)
	for k, v := range args {
		cloned[k] = v
	}
	return cloned
}

func aitableExportOperationBudget(cmd *cobra.Command) time.Duration {
	if cmd != nil {
		if seconds, err := cmd.Flags().GetInt("timeout"); err == nil && seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
	}
	return aitableExportDefaultOperationBudget
}

func aitableExportExplicitCallBudget(cmd *cobra.Command, args map[string]any) time.Duration {
	budget := aitableExportOperationBudget(cmd)
	if rawMS, ok := args["timeoutMs"].(int); ok && rawMS > 0 {
		if need := time.Duration(rawMS)*time.Millisecond + 10*time.Second; need > budget {
			return need
		}
	}
	return budget
}

func aitableExportPollTimeoutMS(remaining time.Duration) int {
	// MCP checks task completion before sleeping, so a tight remaining budget
	// uses the 200ms floor to peek without exceeding the CLI deadline.
	if remaining <= 4*time.Second {
		return aitableExportMinMCPTimeoutMS
	}
	return AitableExportGatewaySafeTimeoutMS
}

func isAitableExportBudgetExpired(err error, opDeadline time.Time) bool {
	if aitableExportNow().Before(opDeadline) {
		return false
	}
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		return cliErr.Code == CodeNetworkTimeout
	}
	return errors.Is(err, context.DeadlineExceeded)
}

func extractAitableExportPendingTaskID(text string) (string, bool) {
	var body map[string]any
	if json.Unmarshal([]byte(text), &body) != nil || body == nil {
		return "", false
	}
	payload := body
	if inner, ok := body["data"].(map[string]any); ok && inner != nil {
		payload = inner
	}
	status, _ := payload["status"].(string)
	if !strings.EqualFold(strings.TrimSpace(status), "pending") {
		return "", false
	}
	if downloadURL, _ := payload["downloadUrl"].(string); strings.TrimSpace(downloadURL) != "" {
		return "", false
	}
	taskID, _ := payload["taskId"].(string)
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return "", false
	}
	return taskID, true
}
