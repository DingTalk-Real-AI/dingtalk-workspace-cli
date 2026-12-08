package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/server"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type admissionNode struct {
	path     string
	children map[string]*admissionNode
	flags    map[string]bool
	confirm  bool
}

func admissionTree(cmd *cobra.Command) *admissionNode {
	node := &admissionNode{path: cmd.CommandPath(), children: map[string]*admissionNode{}, flags: map[string]bool{}}
	if final, ok := contractfinal.RuntimeContractFinal(cmd); ok && final.Safety != nil {
		node.confirm = final.Safety.Confirmation == "user_required"
	}
	visit := func(flag *pflag.Flag) {
		node.flags["--"+flag.Name] = flag.NoOptDefVal == ""
		if flag.Shorthand != "" {
			node.flags["-"+flag.Shorthand] = flag.NoOptDefVal == ""
		}
	}
	cmd.Flags().VisitAll(visit)
	cmd.InheritedFlags().VisitAll(visit)
	for _, child := range cmd.Commands() {
		entry := admissionTree(child)
		node.children[child.Name()] = entry
		for _, alias := range child.Aliases {
			node.children[alias] = entry
		}
	}
	return node
}
func (n *admissionNode) resolve(args []string) (*admissionNode, bool, bool) {
	yes, dry := false, false
	pathDone := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "-") {
			name, value, hasValue := strings.Cut(arg, "=")
			if name == "--yes" || name == "-y" || name == "--user-say-yes" {
				yes = !hasValue
				if hasValue {
					yes, _ = strconv.ParseBool(value)
				}
			}
			if name == "--dry-run" {
				dry = !hasValue
				if hasValue {
					dry, _ = strconv.ParseBool(value)
				}
			}
			if takes, ok := n.flags[name]; ok && takes && !hasValue {
				i++
			}
			continue
		}
		if pathDone {
			continue
		}
		child, ok := n.children[arg]
		if !ok {
			pathDone = true
			continue
		}
		n = child
	}
	return n, yes, dry
}

// NewServerBackend owns one immutable admission index and one live Schema view.
// The actual executor still repeats canonical authorization after PreParseArgs.
func NewServerBackend(runtime *ServerRuntime, maxOutput int) (server.Backend, error) {
	if runtime.initErr != nil {
		return server.Backend{}, runtime.initErr
	}
	ctx := execctx.With(context.Background(), &execctx.Context{Mode: execctx.ModeServer})
	root := newRootCommandWithMode(ctx, runtime.engine, false, true, false)
	index := admissionTree(root)
	runtime.routeIndex.CompareAndSwap(nil, index)
	resolved, err := cli.ResolveSchemaBuild(NewSchemaSourceRootCommand())
	if err != nil {
		return server.Backend{}, err
	}
	view, err := cli.NewSchemaView(resolved)
	if err != nil {
		return server.Backend{}, err
	}
	return server.Backend{
		Execute: func(ctx context.Context, req server.Request) server.Response {
			return ExecuteRequest(ctx, ExecRequest{Runtime: runtime, Argv: req.Argv, ExecCtx: req.Context, Env: req.Env, Stdin: req.Stdin, MaxOutputBytes: maxOutput})
		},
		Preflight: func(ctx context.Context, req server.Request) *server.Response {
			node, yes, dry := index.resolve(req.Argv)
			help := false
			for _, arg := range req.Argv {
				if arg == "--help" || arg == "-h" || arg == "--version" {
					help = true
				}
			}
			if !server.CoarseCheck(req.Argv) {
				return &server.Response{ExitCode: 3, ErrorType: "forbidden", Stderr: "FORBIDDEN_IN_SERVER_MODE"}
			}
			if req.Context.CommandPolicyCheck != nil && req.Context.CommandPolicyCheck(node.path) != nil {
				return &server.Response{ExitCode: 3, ErrorType: "forbidden", Stderr: "FORBIDDEN_IN_SERVER_MODE"}
			}
			if node.confirm && !yes && !dry && !help && (req.Context.Auth.AccessToken != "" || req.Context.Auth.ClientSecret != "") {
				return &server.Response{CommandPath: node.path, ExitCode: 3, ErrorType: "validation", Stderr: "confirmation_required: explicit --yes is required"}
			}
			return nil
		},
		Schema: func(ctx context.Context, product, path string) (any, error) {
			query := strings.TrimSpace(path)
			if product != "" && (query == "" || !strings.HasPrefix(query, product+" ") && !strings.HasPrefix(query, product+".")) {
				query = strings.TrimSpace(product + " " + query)
			}
			return view.Query(query)
		},
	}, nil
}
