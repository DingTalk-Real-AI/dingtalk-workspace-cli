package app

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/execctx"
	"github.com/spf13/cobra"
)

func configureRequestOutputSink(cmd *cobra.Command, path string) error {
	ec, _ := execctx.From(cmd.Context())
	base, err := filepath.EvalSymlinks(ec.FS.AllowedRoot)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	target, err := filepath.Rel(base, path)
	if err != nil {
		root.Close()
		return err
	}
	if err := root.MkdirAll(filepath.Dir(target), 0700); err != nil {
		root.Close()
		return err
	}
	temp := filepath.Join(filepath.Dir(target), fmt.Sprintf(".dws-output-%x", randBytes()))
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		root.Close()
		return err
	}
	state := &outputSinkState{file: f, root: root, tempPath: temp, target: target, original: cmd.OutOrStdout()}
	copy := *ec
	copy.IO.Out = f
	cmd.SetContext(execctx.With(cmd.Context(), &copy))
	cmd.SetContext(context.WithValue(cmd.Context(), outputFileContextKey{}, state))
	cmd.SetOut(f)
	return nil
}

func randBytes() []byte {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		panic("output entropy unavailable")
	}
	return value
}
func (s *outputSinkState) removeTemp() error {
	if s.root != nil {
		return s.root.Remove(s.tempPath)
	}
	return rootRemoveFile(s.tempPath)
}
func (s *outputSinkState) publish() error {
	if s.root != nil {
		return s.root.Rename(s.tempPath, s.target)
	}
	return rootRenameFile(s.tempPath, s.target)
}
func (s *outputSinkState) closeRoot() {
	if s.root != nil {
		_ = s.root.Close()
	}
}
