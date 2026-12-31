package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func isolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	return home
}

func TestUserInstallLifecycle(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			home := isolatedHome(t)
			base := ".claude"
			if agent == "codex" {
				base = ".agents"
			}
			dir := filepath.Join(home, base, "skills", "agentview-verify")
			if path, changed, err := Uninstall(agent); err != nil || path != dir || changed {
				t.Fatalf("absent uninstall: %q %t %v", path, changed, err)
			}
			if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
				t.Fatalf("unexpected side effects: %v %v", files, err)
			}
			path, changed, err := Install(agent)
			if err != nil || !changed || path != dir {
				t.Fatalf("install: %q %t %v", path, changed, err)
			}
			// The installer is a transport for the canonical package. Both copies
			// must be byte-for-byte identical to the shipped source assets.
			for _, rel := range []string{"SKILL.md", "agents/openai.yaml"} {
				got, err := os.ReadFile(filepath.Join(dir, rel))
				if agent == "claude" && rel == "agents/openai.yaml" {
					if !os.IsNotExist(err) {
						t.Fatalf("unexpected Codex metadata: %v", err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				want, err := os.ReadFile(filepath.Join("agentview-verify", rel))
				if err != nil || len(want) == 0 || string(want) != string(got) {
					t.Fatalf("package mismatch %q: %v", rel, err)
				}
			}
			if _, changed, err := Install(agent); err != nil || changed {
				t.Fatalf("repeat: %t %v", changed, err)
			}
			sibling := filepath.Join(filepath.Dir(dir), "another-skill")
			if err := os.Mkdir(sibling, 0700); err != nil {
				t.Fatal(err)
			}
			if _, changed, err := Uninstall(agent); err != nil || !changed {
				t.Fatalf("remove: %t %v", changed, err)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("remaining skill: %v", err)
			}
			if _, err := os.Stat(sibling); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCustomConfig(t *testing.T) {
	home := isolatedHome(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "relative")
	if _, _, err := Install("claude"); err == nil {
		t.Fatal("accepted a relative configuration path")
	}
	custom := filepath.Join(home, "Claude account")
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	dir, changed, err := Install("claude")
	if err != nil || !changed || dir != filepath.Join(custom, "skills", "agentview-verify") {
		t.Fatalf("%q %t %v", dir, changed, err)
	}
	if _, _, err := Install("another"); err == nil {
		t.Fatal("unknown provider accepted")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Fatalf("touched default home: %v", err)
	}
}

func TestPreserveExistingSkill(t *testing.T) {
	for _, file := range []string{"SKILL.md", "agents/openai.yaml", "extra.txt", "agents/extra.json"} {
		t.Run(file, func(t *testing.T) {
			isolatedHome(t)
			dir, _, err := Install("codex")
			if err != nil {
				t.Fatal(err)
			}
			local := filepath.Join(dir, file)
			if err = os.WriteFile(local, []byte("local changes"), 0600); err != nil {
				t.Fatal(err)
			}
			for _, fn := range []func(string) (string, bool, error){Install, Uninstall} {
				if _, changed, err := fn("codex"); err == nil || changed {
					t.Fatalf("changed conflicting package %t %v", changed, err)
				}
				if body, err := os.ReadFile(local); err != nil || string(body) != "local changes" {
					t.Fatalf("lost local edits: %v", err)
				}
				for _, rel := range []string{"SKILL.md", "agents/openai.yaml"} {
					if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func TestSymlinkRefused(t *testing.T) {
	for _, rel := range []string{".agents", ".agents/skills", ".agents/skills/agentview-verify", ".agents/skills/agentview-verify/agents", ".agents/skills/agentview-verify/SKILL.md"} {
		t.Run(rel, func(t *testing.T) {
			home := isolatedHome(t)
			outside := t.TempDir()
			link := filepath.Join(home, rel)
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			for _, fn := range []func(string) (string, bool, error){Install, Uninstall} {
				if _, changed, err := fn("codex"); err == nil || changed {
					t.Fatalf("accepted symlink %t %v", changed, err)
				}
			}
			if files, err := os.ReadDir(outside); err != nil || len(files) > 0 {
				t.Fatalf("wrote through symlink: %v %v", files, err)
			}
			if _, err := os.Readlink(link); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A matching file outside the package is still user-owned. Refuse a link
// even when following it would return the exact bytes the installer expects.
func TestPreserveLinkedAsset(t *testing.T) {
	home := isolatedHome(t)
	dir, _, err := Install("claude")
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "SKILL.md")
	dst := filepath.Join(home, "personal.md")
	if err := os.Rename(src, dst); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dst, src); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := Uninstall("claude"); changed || err == nil {
		t.Fatalf("unexpected success %t %v", changed, err)
	}
	if actual, err := os.Readlink(src); err != nil || actual != dst {
		t.Fatalf("changed symlink %q %v", actual, err)
	}
}

func TestRefuseLinkedClaudeConfigWithTrailingSlash(t *testing.T) {
	home := isolatedHome(t)
	link := filepath.Join(home, "linked")
	outside := t.TempDir()
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", link+string(os.PathSeparator))
	for _, f := range []func(string) (string, bool, error){Install, Uninstall} {
		if _, changed, err := f("claude"); err == nil || changed {
			t.Fatalf("followed config link: %t %v", changed, err)
		}
	}
	if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
		t.Fatalf("touched target: %v %v", files, err)
	}
}

func TestKeepEmptySkillDirectory(t *testing.T) {
	home := isolatedHome(t)
	path := filepath.Join(home, ".agents", "skills", name)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := Install("codex"); err == nil || changed {
		t.Fatalf("replaced directory: %t %v", changed, err)
	}
	if files, err := os.ReadDir(path); err != nil || len(files) != 0 {
		t.Fatalf("changed directory: %v %v", files, err)
	}
}

func TestRemovalRechecksSavedFiles(t *testing.T) {
	isolatedHome(t)
	path, _, err := Install("claude")
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	saved := path + "-moved"
	if err := os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(saved, "SKILL.md")
	if err := os.WriteFile(file, []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := removeSaved(root, saved, []entry{{"SKILL.md", instructions}}); err == nil {
		t.Fatal("missed edit")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "edited" {
		t.Fatalf("lost edit: %s %v", data, err)
	}
}

func TestStatusStates(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			isolatedHome(t)
			if _, st := Status(agent); st != "not_installed" {
				t.Fatalf("absent status: %q", st)
			}
			dir, _, err := Install(agent)
			if err != nil {
				t.Fatal(err)
			}
			if p, st := Status(agent); st != "current" || p != dir {
				t.Fatalf("current status: %q %q", st, p)
			}
			if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("stale copy"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, st := Status(agent); st != "outdated" {
				t.Fatalf("outdated status: %q", st)
			}
		})
	}
	if _, st := Status("unknown-provider"); st != "invalid" {
		t.Fatalf("unknown provider status: %q", st)
	}
}
