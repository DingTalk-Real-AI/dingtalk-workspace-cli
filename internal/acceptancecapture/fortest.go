// Package acceptancecapture records successful standalone unit-test invocations.
// It is imported only by opt-in *_test.go adapters, never by application code.
package acceptancecapture

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/pkg/edition"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type call struct {
	Product   string              `json:"product"`
	Tool      string              `json:"tool"`
	Arguments map[string]any      `json:"arguments"`
	Result    *edition.ToolResult `json:"result"`
}
type frame struct {
	Path  string            `json:"path"`
	Argv  []string          `json:"argv"`
	Files map[string][]byte `json:"files"`
	Stdin string            `json:"stdin"`
	Calls []call            `json:"calls"`
	mu    sync.Mutex
}
type caller struct {
	inner edition.ToolCaller
	frame *frame
}

func (c *caller) Format() string { return c.inner.Format() }
func (c *caller) DryRun() bool   { return c.inner.DryRun() }
func (c *caller) Fields() string { return c.inner.Fields() }
func (c *caller) JQ() string     { return c.inner.JQ() }
func (c *caller) CallTool(ctx context.Context, p, t string, args map[string]any) (*edition.ToolResult, error) {
	result, err := c.inner.CallTool(ctx, p, t, args)
	if err == nil && result != nil {
		raw, _ := json.Marshal(call{Product: p, Tool: t, Arguments: args, Result: result})
		var copy call
		if json.Unmarshal(raw, &copy) == nil {
			c.frame.mu.Lock()
			c.frame.Calls = append(c.frame.Calls, copy)
			c.frame.mu.Unlock()
		}
	}
	return result, err
}

func EnableForTest(directory, source string, inventoryPaths ...string) {
	allowed := map[string]bool{}
	if len(inventoryPaths) > 0 && inventoryPaths[0] != "" {
		raw, err := os.ReadFile(inventoryPaths[0])
		if err != nil {
			panic(err)
		}
		var entries []struct{ Path string }
		if err = json.Unmarshal(raw, &entries); err != nil {
			panic(err)
		}
		for _, entry := range entries {
			allowed[entry.Path] = true
		}
	}
	var sequence atomic.Uint64
	corecmd.RegisterExecutionCaptureForTest(func(cmd *cobra.Command, args []string) func(error) {
		inner := helpers.Caller(helpers.CommandContext(cmd))
		// Preserve optional discovery/managed-identity interfaces exactly. Those
		// specialized test callers are left untouched instead of approximating them.
		if inner == nil {
			return nil
		}
		path := strings.TrimPrefix(cmd.CommandPath(), "dws ")
		if final, ok := contractfinal.RuntimeContractFinal(cmd); ok && final.Identity != nil && final.Identity.CLIPath != "" {
			path = final.Identity.CLIPath
		}
		if explicit := cmd.Annotations["dws.acceptance.capture.path"]; explicit != "" {
			path = explicit
		}
		if len(allowed) > 0 && !allowed[path] {
			return nil
		}
		if flag := cmd.Flags().Lookup("dry-run"); flag != nil && flag.Value.String() == "true" {
			return nil
		}
		if explicit := cmd.Annotations["dws.acceptance.capture.path"]; explicit != "" {
			path = explicit
		}
		f := &frame{Path: path, Argv: append(strings.Fields(path), args...), Files: map[string][]byte{}}
		seen := map[string]bool{}
		flag := func(v *pflag.Flag) {
			if seen[v.Name] || (!v.Changed && cmd.Annotations["dws.acceptance.capture.path"] == "") || v.Name == "token" || v.Name == "client-secret" {
				return
			}
			seen[v.Name] = true
			values := []string{v.Value.String()}
			if list, ok := v.Value.(pflag.SliceValue); ok {
				values = []string{strings.Join(list.GetSlice(), ",")}
			}
			for _, value := range values {
				isPath := v.Name == "file" || v.Name == "input" || v.Name == "source" || v.Name == "plan" || v.Name == "checkpoint" || strings.HasSuffix(v.Name, "-file") || strings.HasPrefix(value, "@")
				if isPath && value != "" && value != "-" && !strings.HasPrefix(value, "{") && !strings.HasPrefix(value, "[") && !strings.Contains(value, "://") {
					prefix := ""
					p := value
					if strings.HasPrefix(p, "@") {
						prefix = "@"
						p = strings.TrimPrefix(p, "@")
					}
					if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Size() <= 1<<20 {
						if data, err := os.ReadFile(p); err == nil {
							name := filepath.Base(p)
							if _, exists := f.Files[name]; exists {
								name = fmt.Sprintf("input-%d%s", len(f.Files), filepath.Ext(p))
							}
							f.Files[name] = data
							value = prefix + name
						}
					}
				}
				f.Argv = append(f.Argv, "--"+v.Name+"="+value)
			}
		}
		cmd.Flags().VisitAll(flag)
		cmd.InheritedFlags().VisitAll(flag)
		if buffer, ok := cmd.InOrStdin().(interface{ Bytes() []byte }); ok {
			f.Stdin = string(buffer.Bytes())
		}
		if r, ok := cmd.InOrStdin().(io.ReadSeeker); ok {
			if pos, err := r.Seek(0, io.SeekCurrent); err == nil {
				if b, err := io.ReadAll(io.LimitReader(r, 1<<20)); err == nil {
					f.Stdin = string(b)
				}
				_, _ = r.Seek(pos, io.SeekStart)
			}
		}
		wrapped := wrapCaller(inner, f)
		if wrapped == nil {
			return nil
		}
		previous := cmd.Context()
		cmd.SetContext(helpers.WithCaller(previous, wrapped))
		return func(err error) {
			cmd.SetContext(helpers.RestoreCallerForTest(cmd.Context(), previous))
			f.mu.Lock()
			defer f.mu.Unlock()
			if err != nil || len(f.Calls) == 0 {
				return
			}
			data, err := json.Marshal(f)
			if err != nil {
				return
			}
			if err = os.MkdirAll(directory, 0700); err != nil {
				panic(err)
			}
			name := fmt.Sprintf("%s-%06d.json", source, sequence.Add(1))
			if err = os.WriteFile(filepath.Join(directory, name), append(data, '\n'), 0600); err != nil {
				panic(err)
			}
		}
	})
}

type support interface {
	SupportsMCPTool(context.Context, string, string) (bool, error)
}
type resolver interface {
	ResolveToolProduct(context.Context, []string, string) (string, error)
}
type readCaller struct{ *caller }

func (c *readCaller) CallReadTool(ctx context.Context, p, t string, args map[string]any) (*edition.ToolResult, error) {
	r, e := c.inner.(edition.ReadToolCaller).CallReadTool(ctx, p, t, args)
	if e == nil && r != nil {
		raw, _ := json.Marshal(call{Product: p, Tool: t, Arguments: args, Result: r})
		var cp call
		if json.Unmarshal(raw, &cp) == nil {
			c.frame.mu.Lock()
			c.frame.Calls = append(c.frame.Calls, cp)
			c.frame.mu.Unlock()
		}
	}
	return r, e
}

type supportCaller struct{ *caller }

func (c *supportCaller) SupportsMCPTool(ctx context.Context, p, t string) (bool, error) {
	return c.inner.(support).SupportsMCPTool(ctx, p, t)
}

type readSupportCaller struct{ *readCaller }

func (c *readSupportCaller) SupportsMCPTool(ctx context.Context, p, t string) (bool, error) {
	return c.inner.(support).SupportsMCPTool(ctx, p, t)
}

type resolverCaller struct{ *caller }

func (c *resolverCaller) ResolveToolProduct(ctx context.Context, p []string, t string) (string, error) {
	return c.inner.(resolver).ResolveToolProduct(ctx, p, t)
}

type whiteboardPreview interface {
	CallWhiteboardTemplatePreview(context.Context, string, map[string]any) (*edition.ToolResult, error)
}
type whiteboardCaller struct{ *caller }

func (c *whiteboardCaller) CallWhiteboardTemplatePreview(ctx context.Context, tool string, args map[string]any) (*edition.ToolResult, error) {
	return c.inner.(whiteboardPreview).CallWhiteboardTemplatePreview(ctx, tool, args)
}

func wrapCaller(inner edition.ToolCaller, f *frame) edition.ToolCaller {
	base := &caller{inner: inner, frame: f}
	_, read := inner.(edition.ReadToolCaller)
	_, supports := inner.(support)
	_, resolves := inner.(resolver)
	_, preview := inner.(whiteboardPreview)
	expected := 5
	if preview {
		expected++
	}
	if read {
		expected++
	}
	if supports {
		expected++
	}
	if resolves {
		expected++
	}
	if reflect.TypeOf(inner).NumMethod() != expected {
		return nil
	}
	switch {
	case preview && !read && !supports && !resolves:
		return &whiteboardCaller{base}
	case read && supports && !resolves:
		return &readSupportCaller{&readCaller{base}}
	case read && !supports && !resolves:
		return &readCaller{base}
	case supports && !read && !resolves:
		return &supportCaller{base}
	case resolves && !read && !supports:
		return &resolverCaller{base}
	case !read && !supports && !resolves:
		return base
	}
	return nil
}
