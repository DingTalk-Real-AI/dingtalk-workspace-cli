package skillstate

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/skillprovenance"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageSkillStateReadWriteRemoveAndErrors(t *testing.T) {
	t.Setenv("DWS_CONFIG_DIR", "")
	home := t.TempDir()
	if state, readable, err := Read(home); err != nil || readable || state != nil {
		t.Fatalf("missing = %#v, %v, %v", state, readable, err)
	}
	want := State{
		Version:        "1.2.3",
		OfficialSkills: []string{"dingtalk-b", "dingtalk-a", "dingtalk-a"},
		UpdatedSkills:  []string{"dingtalk-a"},
		ManagedSkills: []skillprovenance.Record{
			{Name: "dingtalk-b", Version: "old"},
			{Name: "dingtalk-a", Version: "1"},
			{Name: "dingtalk-b", Version: "2"},
		},
	}
	if err := Write(home, want); err != nil {
		t.Fatal(err)
	}
	got, readable, err := Read(home)
	if err != nil || !readable || !reflect.DeepEqual(got.OfficialSkills, []string{"dingtalk-a", "dingtalk-b"}) {
		t.Fatalf("round trip = %#v, %v, %v", got, readable, err)
	}
	if !reflect.DeepEqual(got.ManagedSkills, []skillprovenance.Record{{Name: "dingtalk-a", Version: "1"}, {Name: "dingtalk-b", Version: "2"}}) {
		t.Fatalf("managed skills = %#v", got.ManagedSkills)
	}
	if names := ManagedSkillNames(got); !reflect.DeepEqual(names, map[string]bool{"dingtalk-a": true, "dingtalk-b": true}) {
		t.Fatalf("managed names = %#v", names)
	}
	if names := ManagedSkillNames(nil); len(names) != 0 {
		t.Fatalf("nil managed names = %#v", names)
	}
	if err := Remove(home); err != nil {
		t.Fatal(err)
	}
	if err := Remove(home); err != nil {
		t.Fatal(err)
	}
	badHome := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(Path(badHome)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(badHome), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Read(badHome); err == nil || !strings.Contains(err.Error(), "不可读") {
		t.Fatalf("malformed = %v", err)
	}
	blocked := filepath.Join(t.TempDir(), "home-file")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Write(blocked, State{}); err == nil {
		t.Fatal("blocked write succeeded")
	}
	failure := errors.New("denied")
	testseam.Swap(t, &skillStateReadFile, func(string) ([]byte, error) { return nil, failure })
	if _, _, err := Read(blocked); !errors.Is(err, failure) {
		t.Fatal("blocked read succeeded")
	}
	testseam.Swap(t, &skillStateRemove, func(string) error { return failure })
	if err := Remove(blocked); !errors.Is(err, failure) {
		t.Fatal("blocked remove succeeded")
	}
	configured := t.TempDir()
	t.Setenv("DWS_CONFIG_DIR", "  "+configured+"  ")
	if Path("ignored") != filepath.Join(configured, stateFile) {
		t.Fatal("configured path ignored")
	}
}

func TestCrossPlatformCoverageIsLegacyOfficialSkillName(t *testing.T) {
	for _, name := range []string{"dingtalk-aitable", "dingtalk-devdoc", "dws-shared"} {
		if !IsLegacyOfficialSkillName(name) {
			t.Fatalf("historical official Skill %q not recognized", name)
		}
	}
	for _, name := range []string{"dingtalk-custom", "other-skill", ""} {
		if IsLegacyOfficialSkillName(name) {
			t.Fatalf("user Skill %q must not be treated as historical official", name)
		}
	}
}

func TestCrossPlatformCoverageMultiTargetObservation(t *testing.T) {
	const anchor = "dingtalk-shared"
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	canonical := filepath.Join(parent, "canonical")
	destination := filepath.Join(parent, "adapter")
	for _, root := range []string{canonical, destination} {
		skill := filepath.Join(root, anchor)
		if err := os.MkdirAll(skill, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, input := range [][3]string{
		{destination, canonical, ""},
		{filepath.Join(parent, "missing"), canonical, anchor},
		{destination, canonical, "missing-anchor"},
		{destination, filepath.Join(parent, "missing"), anchor},
	} {
		if target, ok := ObserveMultiTarget(input[0], input[1], input[2]); ok {
			t.Fatalf("accepted invalid destination: %+v", target)
		}
	}
	copied, ok := ObserveMultiTarget(destination, canonical, anchor)
	if !ok || copied.Method != SkillCopy || !SameMultiTargetPath(copied.Path, destination) {
		t.Fatalf("copy receipt: %+v, %v", copied, ok)
	}

	// Exercise relative links without requiring the Windows symlink privilege.
	relative, err := filepath.Rel(destination, filepath.Join(canonical, anchor))
	if err != nil {
		t.Fatal(err)
	}
	t.Run("canonical link", func(t *testing.T) {
		testseam.Swap(t, &skillStateReadlink, func(string) (string, error) { return relative, nil })
		linked, ok := ObserveMultiTarget(destination, canonical, anchor)
		if !ok || linked.Method != SkillLink || !SameMultiTargetPath(linked.Canonical, canonical) {
			t.Fatalf("link receipt: %+v, %v", linked, ok)
		}
		merged := MergeMultiTargets([]MultiTarget{copied}, []MultiTarget{linked, {Path: canonical, Method: SkillCopy}})
		if len(merged) != 2 || merged[0] != linked || merged[1].Path != canonical {
			t.Fatalf("merged receipts: %+v", merged)
		}
	})
	t.Run("junction trailing separator", func(t *testing.T) {
		// Windows NTFS junctions return an absolute target with a trailing
		// path separator from os.Readlink.
		target := filepath.Join(canonical, anchor) + string(filepath.Separator)
		testseam.Swap(t, &skillStateReadlink, func(string) (string, error) { return target, nil })
		linked, ok := ObserveMultiTarget(destination, canonical, anchor)
		if !ok || linked.Method != SkillLink || !SameMultiTargetPath(linked.Canonical, canonical) {
			t.Fatalf("junction link receipt: %+v, %v", linked, ok)
		}
	})
	t.Run("foreign link", func(t *testing.T) {
		testseam.Swap(t, &skillStateReadlink, func(string) (string, error) { return filepath.Join(parent, "other", anchor), nil })
		if _, ok := ObserveMultiTarget(destination, canonical, anchor); ok {
			t.Fatal("accepted foreign link")
		}
	})
	t.Run("junction target", func(t *testing.T) {
		junction := filepath.Join(canonical, anchor) + string(filepath.Separator)
		testseam.Swap(t, &skillStateReadlink, func(string) (string, error) { return junction, nil })
		linked, ok := ObserveMultiTarget(destination, canonical, anchor)
		if !ok || linked.Method != SkillLink || !SameMultiTargetPath(linked.Canonical, canonical) {
			t.Fatalf("junction receipt: %+v, %v", linked, ok)
		}
	})
	if !SameMultiTargetPath(filepath.Join(canonical, "..", "canonical"), canonical) ||
		SameMultiTargetPath(destination, canonical) ||
		SameMultiTargetPath(strings.ToUpper(canonical), canonical) != (filepath.Separator == '\\') {
		t.Fatal("incorrect native path equivalence")
	}
	t.Run("case-insensitive target", func(t *testing.T) {
		testseam.Swap(t, &multiTargetFoldPathCase, true)
		if !SameMultiTargetPath(strings.ToUpper(canonical), canonical) {
			t.Fatal("case variants should refer to the same Windows install target")
		}
	})
	t.Run("case-sensitive target", func(t *testing.T) {
		testseam.Swap(t, &multiTargetFoldPathCase, false)
		if SameMultiTargetPath(strings.ToUpper(canonical), canonical) {
			t.Fatal("case variants should remain separate on a case-sensitive target")
		}
	})
}
