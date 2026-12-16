package app

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/keychain"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Explicitly opt-in: export declarations without executing a command or loading
// a developer's profiles/plugins. The acceptance runner executes real binaries.
func TestAllCommandsExportInventory(t *testing.T) {
	output := os.Getenv("DWS_ALL_COMMANDS_INVENTORY")
	if output == "" {
		t.Skip("set DWS_ALL_COMMANDS_INVENTORY for the acceptance inventory")
	}
	home := t.TempDir()
	for k, v := range map[string]string{"HOME": home, "DWS_CONFIG_DIR": filepath.Join(home, "config"), keychain.StorageDirEnv: filepath.Join(home, "keychain"), keychain.DisableKeychainEnv: "1", "DO_NOT_TRACK": "1", "DWS_SERVER_URL": "", "DWS_CONNECT_NO_INSTALL": "1"} {
		t.Setenv(k, v)
	}
	type flag struct {
		Name, Type, Default, Usage string
		Required                   bool
		Own                        bool
		Annotations                map[string][]string
	}
	type entry struct {
		Path, Use, Short, Example string
		Aliases                   []string
		Flags                     []flag
		Annotations               map[string]string
		Runnable, Leaf            bool
		Hidden                    bool
	}
	var entries []entry
	root := NewRootCommand()
	var walk func(*cobra.Command, bool)
	walk = func(c *cobra.Command, hidden bool) {
		hidden = hidden || c.Hidden
		e := entry{Path: strings.TrimPrefix(c.CommandPath(), "dws "), Use: c.Use, Short: c.Short, Example: c.Example, Aliases: c.Aliases, Annotations: c.Annotations, Runnable: c.Runnable(), Leaf: !c.HasSubCommands(), Hidden: hidden}
		seen := map[string]bool{}
		capture := func(f *pflag.Flag) {
			if seen[f.Name] {
				return
			}
			seen[f.Name] = true
			e.Flags = append(e.Flags, flag{f.Name, f.Value.Type(), f.DefValue, f.Usage, len(f.Annotations[cobra.BashCompOneRequiredFlag]) > 0, c.LocalFlags().Lookup(f.Name) != nil, f.Annotations})
		}
		c.Flags().VisitAll(capture)
		c.InheritedFlags().VisitAll(capture)
		entries = append(entries, e)
		for _, child := range c.Commands() {
			walk(child, hidden)
		}
	}
	walk(root, false)
	b, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(output, append(b, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	// The owned proxy terminates TLS locally; no system trust/keychain changes.
	if prefix := os.Getenv("DWS_ALL_COMMANDS_TLS"); prefix != "" {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "DWS owned Mock fixture"}, DNSNames: []string{"fixture.oss-cn-hangzhou.aliyuncs.com", "*.dingtalk.com", "*.dingtalk.cn", "example.com", "example.invalid"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(prefix+".pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}), 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(prefix+".key", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("exported %d tree nodes", len(entries))
}
