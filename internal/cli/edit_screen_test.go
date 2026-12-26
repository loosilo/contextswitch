package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

func TestEditSavePreservesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	original := `# personal file
contexts:
  base:
    env: {KEEP: inherited}
  local:
    extends: base # my parent
    confirm: true
    description: my work
    expires: 2h
    env:
      HAND: untouched # keep this
      APP_ENV: dev # environment
`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	d := &editData{original: "local", a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, home: t.TempDir(), stderr: io.Discard}}
	err = d.Save(ui.EditDraft{Name: "local", Changes: map[string]string{"env.APP_ENV": "staging"}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	for _, want := range []string{"# personal file", "extends: base # my parent", "confirm: true", "expires: 2h", "description: my work", "HAND: untouched # keep this", "APP_ENV: staging # environment"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("lost %s:\n%s", want, b)
		}
	}
	cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	_, settings, err := cfg.Resolve("local")
	if err != nil || settings["env.KEEP"] != "inherited" {
		t.Fatalf("inheritance lost: %v %v", settings, err)
	}
}

func TestEditSaveReportsWhatTheSavedSettingsWere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	original := `contexts:
  survey:
    env: {MIN_COUNT: "10"}
  estuary:
    extends: survey
    env:
      SURVEY_SEASON: winter
      SURVEY_SITE: estuary
      LOGIN: Sunny-Day-2024
`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: &out, width: 60}
	err = (&editData{original: "estuary", a: a}).Save(ui.EditDraft{
		Name: "estuary",
		Changes: map[string]string{
			"env.MIN_COUNT":     "20",
			"env.SURVEY_LABEL":  "",
			"env.SURVEY_SEASON": "winter",
			"env.LOGIN":         "Cloudy-Day-2025",
		},
		Removed: map[string]bool{"SURVEY_SITE": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`(?m)^  MIN_COUNT +20  was 10$`,
		`(?m)^  SURVEY_LABEL +""  was not set$`,
		`(?m)^  SURVEY_SITE +not set  was estuary$`,
		`(?m)^  LOGIN +` + mask + `  was ` + mask + `$`,
	} {
		if !regexp.MustCompile(want).MatchString(out.String()) {
			t.Errorf("missing %s in:\n%s", want, &out)
		}
	}
	for _, absent := range []string{"SURVEY_SEASON", "Sunny-Day-2024", "Cloudy-Day-2025"} {
		if strings.Contains(out.String(), absent) {
			t.Errorf("unexpected %q in:\n%s", absent, &out)
		}
	}
}

func TestEditProductionProfileRetainsGuard(t *testing.T) {
	awsPath := filepath.Join(t.TempDir(), "aws-config")
	if err := os.WriteFile(awsPath, []byte("[profile harbor-prod/ReadOnly]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", awsPath)
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	d := &editData{a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: io.Discard}}
	if err := d.Save(ui.EditDraft{Name: "work", Changes: map[string]string{"aws.profile": "harbor-prod/ReadOnly"}}); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Contexts["work"].Confirm {
		t.Fatal("production saved without guard")
	}
}
func TestEditRefusesOppositeInheritedVariableKind(t *testing.T) {
	t.Setenv("COSWITCH_KEYCHAIN", filepath.Join(t.TempDir(), "does-not-exist.keychain-db"))
	for _, kind := range []string{"env", "secrets"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			original := "contexts:\n  base:\n    " + kind + ": {TOKEN: original}\n  work:\n    extends: base\n"
			if err := os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			d := &editData{original: "work", a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: io.Discard}}
			draft := ui.EditDraft{Name: "work"}
			if kind == "secrets" {
				draft.Changes = map[string]string{"env.TOKEN": "replacement"}
			} else {
				draft.Secrets = map[string]string{"TOKEN": "replacement"}
			}
			if err := d.Save(draft); err == nil {
				t.Fatal("opposite inherited setting accepted")
			}
			b, err := os.ReadFile(path)
			if err != nil || string(b) != original {
				t.Fatal("refused edit changed file")
			}
		})
	}
}

func TestEditSaveFailureKeepsExistingBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	original := "contexts:\n  local: {env: {APP_ENV: dev}}\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	d := &editData{original: "local", a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: io.Discard}}
	if err := d.Save(ui.EditDraft{Name: "local", Changes: map[string]string{"env.APP_ENV": "changed"}}); err == nil {
		t.Fatal("unwritable save succeeded")
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != original {
		t.Fatal("failed save changed file")
	}
}

func TestEditProductionGuardIncludesAWSAccountMetadata(t *testing.T) {
	for _, tc := range []struct {
		account string
		confirm bool
	}{
		{"harbor-prod", true},
		{"harbor-production", true},
		{"harbor-staging", false},
	} {
		t.Run(tc.account, func(t *testing.T) {
			home := t.TempDir()
			awsPath := filepath.Join(home, ".aws", "config")
			if err := os.MkdirAll(filepath.Dir(awsPath), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(awsPath, []byte("[profile live]\n# account: "+tc.account+"\nsso_account_id = 111122223333\nsso_role_name = ReadOnly\n"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AWS_CONFIG_FILE", awsPath)
			path := filepath.Join(home, "config.yaml")
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			d := &editData{a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, home: home, stderr: io.Discard}}
			if err := d.Save(ui.EditDraft{Name: "work", Changes: map[string]string{"aws.profile": "live"}}); err != nil {
				t.Fatal(err)
			}
			cfg, err = config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Contexts["work"].Confirm; got != tc.confirm {
				t.Fatalf("live in %s: confirm = %v, want %v", tc.account, got, tc.confirm)
			}
		})
	}
}

func TestEditUnreadableAWSMetadataKeepsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	original := "contexts:\n  local: {env: {APP_ENV: dev}}\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", dir)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	d := &editData{original: "local", a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, home: dir, stderr: io.Discard}}
	err = d.Save(ui.EditDraft{Name: "local", Changes: map[string]string{"aws.profile": "live"}})
	if err == nil || !strings.Contains(err.Error(), "read AWS profiles") {
		t.Fatalf("unreadable account metadata accepted: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != original {
		t.Fatal("failed metadata read changed file")
	}
}

func TestEditInvalidLaneKeepsFile(t *testing.T) {
	for _, key := range []string{"aws.profile", "kubernetes.context"} {
		t.Run(key, func(t *testing.T) {
			w := newHereWorld(t)
			before, err := os.ReadFile(w.a.cfg.Path)
			if err != nil {
				t.Fatal(err)
			}
			d := &editData{a: w.a}
			err = d.Save(ui.EditDraft{Name: "typo", Changes: map[string]string{key: "ledgr-dev"}})
			if err == nil {
				t.Fatal("unknown lane saved")
			}
			after, err := os.ReadFile(w.a.cfg.Path)
			if err != nil || string(after) != string(before) {
				t.Fatal("invalid lane changed the file")
			}
		})
	}
}
func TestEditKubectlChoicesUseSharedSource(t *testing.T) {
	w := newHereWorld(t)
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	d := &editData{a: w.a}
	items, err := d.Choices("kubernetes.context", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if strings.Contains(it.Note, ".local/state/") {
			t.Fatalf("internal source: %+v", it)
		}
	}
}
func TestEditInitFileBecomesIndented(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("contexts: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ledger", "docs", "checkout"} {
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		d := &editData{a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: io.Discard}}
		if err := d.Save(ui.EditDraft{Name: name, Changes: map[string]string{"env.APP_ENV": name}}); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ledger", "docs", "checkout"} {
		if !strings.Contains(string(b), "\n  "+name+":\n") {
			t.Errorf("context %s not indented:\n%s", name, b)
		}
	}
}

func TestEditNoneClearsLocalAndInheritedNamespacePins(t *testing.T) {
	for _, owner := range []string{"base", "desk"} {
		t.Run(owner, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			text := "contexts:\n  base: {}\n  desk:\n    extends: base # parent\n"
			if err := os.WriteFile(path, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			cfg.Set(owner, "kubernetes.kubectl_namespace", "jobs")
			cfg.Set(owner, "kubernetes.kubectl", "false")
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			d := &editData{original: "desk", a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: io.Discard}}
			if err := d.Save(ui.EditDraft{Name: "desk", Changes: map[string]string{"kubernetes.context": "", "kubernetes.namespace": "", "kubernetes.kubectl_namespace": "", "kubernetes.kubectl": ""}}); err != nil {
				t.Fatal(err)
			}
			cfg, err = config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			_, s, err := cfg.Resolve("desk")
			if err != nil {
				t.Fatal(err)
			}
			if s["kubernetes.kubectl_namespace"] != "" || s["kubernetes.kubectl"] != "" {
				t.Fatal("none retained a namespace pin or kubectl opt-out")
			}
		})
	}
}

func TestEditRemovalKeepsSecretWhenFileCannotBeSaved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	original := "contexts:\n  desk:\n    secrets: {TOKEN: desk/TOKEN}\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	store := memorySecrets{"desk/TOKEN": "kept"}
	a := &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: io.Discard, openSecrets: func() (secret.Store, error) { return store, nil }}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	d := &editData{original: "desk", a: a}
	if err := d.Save(ui.EditDraft{Name: "desk", Removed: map[string]bool{"TOKEN": true}}); err == nil {
		t.Fatal("unwritable save succeeded")
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != original || store["desk/TOKEN"] != "kept" {
		t.Fatal("failed save lost file or secret")
	}
}

func TestEditRemovalSavesWhenSecretStoreIsUnavailable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("contexts:\n  desk:\n    secrets: {TOKEN: desk/TOKEN}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	store := memorySecrets{"desk/TOKEN": "kept"}
	a := &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: &out, openSecrets: func() (secret.Store, error) { return unavailableRemovalSecrets{store}, nil }}
	d := &editData{original: "desk", a: a}
	if err := d.Save(ui.EditDraft{Name: "desk", Removed: map[string]bool{"TOKEN": true}}); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Contexts["desk"].Settings["secrets.TOKEN"] != "" || store["desk/TOKEN"] != "kept" {
		t.Fatal("removal lost file edit or failed-store item")
	}
	if !strings.Contains(out.String(), "retry with `coswitch secret prune`") {
		t.Fatalf("missing cleanup repair: %s", out.String())
	}
}

func TestEditNoneOnlyWritesNullForInheritedLaneKeys(t *testing.T) {
	for _, parent := range []bool{false, true} {
		t.Run(fmt.Sprint(parent), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			text := "contexts:\n  desk:\n    aws: {profile: local, region: eu-west-1}\n    kubernetes: {context: dev, namespace: jobs}\n    folder: /tmp\n"
			if parent {
				text = "contexts:\n  base:\n    aws: {profile: local}\n    kubernetes: {context: dev}\n    folder: /tmp\n  desk:\n    extends: base # parent\n"
			}
			if err := os.WriteFile(path, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			d := &editData{original: "desk", a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: io.Discard}}
			changes := map[string]string{"aws.profile": "", "kubernetes.context": "", "folder": ""}
			if !parent { // the form clears what goes with a setting too, when it is there
				changes["aws.region"], changes["kubernetes.namespace"] = "", ""
			}
			if err := d.Save(ui.EditDraft{Name: "desk", Changes: changes}); err != nil {
				t.Fatal(err)
			}
			cfg, err = config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			_, s, err := cfg.Resolve("desk")
			if err != nil {
				t.Fatal(err)
			}
			if len(s) != 0 {
				t.Fatalf("cleared lanes retained values: %v", s)
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if parent {
				if strings.Count(string(b), "null") != 3 {
					t.Fatalf("only three inherited keys need null:\n%s", b)
				}
			} else if strings.Contains(string(b), "null") || strings.Contains(string(b), "aws:") || strings.Contains(string(b), "kubernetes:") || strings.Contains(string(b), "folder:") {
				t.Fatalf("redundant clears:\n%s", b)
			}
		})
	}
}

func TestEditSuggestsExistingHomeFolderAndNearestProfile(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "code", "data-lake"), 0700); err != nil {
		t.Fatal(err)
	}
	awsPath := filepath.Join(home, "aws-config")
	if err := os.WriteFile(awsPath, []byte("[default]\n[profile local]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", awsPath)
	var out bytes.Buffer
	d := &editData{a: emptyApp(t, &out, home)}
	if got := d.Suggestion("folder", "code/data-lake", nil); got != "~/code/data-lake" {
		t.Fatalf("folder suggestion %q", got)
	}
	if got := d.Suggestion("aws.profile", "locla", nil); got != "local" {
		t.Fatalf("profile suggestion %q", got)
	}
}

func TestEditClearThenReplaceDoesNotRestoreNamespacePin(t *testing.T) {
	for _, owner := range []string{"base", "desk"} {
		t.Run(owner, func(t *testing.T) {
			w := newHereWorld(t)
			w.a.cfg.SetContextKey("base", "description", "parent")
			w.a.cfg.SetContextKey("desk", "extends", "base")
			w.a.cfg.Set(owner, "kubernetes.kubectl_namespace", "jobs")
			if err := w.a.cfg.Save(); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(w.a.cfg.Path)
			if err != nil {
				t.Fatal(err)
			}
			w.a.cfg = cfg
			d := &editData{a: w.a, original: "desk"}
			err = d.Save(ui.EditDraft{Name: "desk", Changes: map[string]string{"kubernetes.context": "rancher-desktop", "kubernetes.namespace": "payments", "kubernetes.kubectl_namespace": ""}})
			if err != nil {
				t.Fatal(err)
			}
			cfg, err = config.Load(w.a.cfg.Path)
			if err != nil {
				t.Fatal(err)
			}
			_, s, err := cfg.Resolve("desk")
			if err != nil {
				t.Fatal(err)
			}
			if s["kubernetes.kubectl_namespace"] != "" || s["kubernetes.namespace"] != "payments" {
				t.Fatalf("old pin changed replacement: %v", s)
			}
		})
	}
}

func TestEditFolderRepairUsesNearbyRealSiblings(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"api", "api-gateway", "service-a", "service-b", "資料"} {
		if err := os.MkdirAll(filepath.Join(home, "code", name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "code", "api-gatewa"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := emptyApp(t, &out, home)
	a.cfg.SetContextKey("other-project", "folder", "~/code/api")
	if err := a.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	var err error
	a.cfg, err = config.Load(a.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	d := &editData{a: a}
	for _, tt := range []struct{ typed, want string }{
		{"~/code/api-gatway", "~/code/api-gateway"},
		{"~/code/api-gatewya", "~/code/api-gateway"},
		{filepath.Join(home, "code", "api-gatway"), filepath.Join(home, "code", "api-gateway")},
		{"~/code/資科", "~/code/資料"},
		{"~/code/something-else", ""},
		{"~/code/service-c", ""},
		{"~/missing/api-gatway", ""},
		{"code/api-gatway", ""},
	} {
		t.Run(tt.typed, func(t *testing.T) {
			if got := d.Suggestion("folder", tt.typed, nil); got != tt.want {
				t.Fatalf("repair %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEditClearKeepsExistingLaneOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	original := "contexts:\n  base:\n    folder: /tmp\n    aws: {profile: local}\n    kubernetes: {context: dev}\n  desk:\n    extends: base # parent\n    folder: /tmp # folder\n    aws: {profile: local}\n    kubernetes: {context: dev}\n    env: {KEEP: hand}\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	d := &editData{original: "desk", a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: io.Discard}}
	if err := d.Save(ui.EditDraft{Name: "desk", Changes: map[string]string{"folder": "", "aws.profile": "", "kubernetes.context": ""}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	desk := string(b)[strings.Index(string(b), "  desk:"):]
	last := -1
	for _, key := range []string{"extends:", "folder:", "aws:", "kubernetes:", "env:"} {
		i := strings.Index(desk, key)
		if i < last || i < 0 {
			t.Fatalf("lane order changed:\n%s", desk)
		}
		last = i
	}
	if !strings.Contains(desk, "# folder") {
		t.Fatal("folder comment lost")
	}
}

func TestEditReportsSaveBeforeWrappedSecretCleanup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	item := "api-staging/DB_PASSWORD/abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if err := os.WriteFile(path, []byte("contexts:\n  api-staging:\n    secrets: {DB_PASSWORD: "+item+"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	store := memorySecrets{item: "private"}
	a := &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: &out, width: 60, openSecrets: func() (secret.Store, error) { return store, nil }}
	if err := (&editData{original: "api-staging", a: a}).Save(ui.EditDraft{Name: "api-staging", Removed: map[string]bool{"DB_PASSWORD": true}}); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if _, ok := store[item]; ok {
		t.Fatal("cleanup did not delete the secret item")
	}
	savedAt := strings.Index(text, "Saved ")
	if savedAt < 0 || strings.Index(text, "Deleted ") < savedAt {
		t.Fatalf("cleanup precedes save:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if ansi.StringWidth(line) > 60 {
			t.Fatalf("status exceeds 60 columns: %s", line)
		}
	}
}

func TestEditCanSaveTheOfferedHomeFolder(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	d := &editData{a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, home: home, stderr: io.Discard}}
	if err := d.Save(ui.EditDraft{Name: "home", Changes: map[string]string{"folder": "~"}}); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, _, err := cfg.Resolve("home")
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Folder != "~" {
		t.Fatalf("home folder saved as %q", ctx.Folder)
	}
}

func TestEditFolderRepairUsesTheActualAnchoredParent(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	for _, dir := range []string{home, filepath.Join(root, "project"), filepath.Join(root, "tree", "branch"), filepath.Join(root, "tree", "project")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "tree", "branch"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	d := &editData{a: &app{reg: plugins.NewRegistry(nil), home: home}}
	parent, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ value, want string }{
		{"~/../prject", filepath.Join(parent, "project")},
		{root + "/link/../prject", filepath.Join(parent, "tree", "project")},
	} {
		if got := d.Suggestion("folder", tt.value, nil); got != tt.want {
			t.Errorf("%q suggests %q, want %q", tt.value, got, tt.want)
		}
	}
}

func TestEditCleanupFailureFitsNarrowTerminal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	item := "api-staging/DB_PASSWORD/abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if err := os.WriteFile(path, []byte("contexts:\n  api-staging:\n    secrets: {DB_PASSWORD: "+item+"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	store := memorySecrets{item: "private"}
	a := &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: &out, width: 60, openSecrets: func() (secret.Store, error) { return unavailableRemovalSecrets{store}, nil }}
	if err := (&editData{original: "api-staging", a: a}).Save(ui.EditDraft{Name: "api-staging", Removed: map[string]bool{"DB_PASSWORD": true}}); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if store[item] != "private" || !strings.Contains(text, "coswitch secret prune") || strings.Index(text, "Saved ") > strings.Index(text, "Could not clean") {
		t.Fatalf("cleanup failure lost item or repair:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if ansi.StringWidth(line) > 60 {
			t.Fatalf("status exceeds 60 columns: %s", line)
		}
	}
}

// Clearing a variable whose value is an inherited secret leaves the parent's secret alone.
func TestEditClearsAnInheritedSecretInTheChildOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("contexts:\n  base:\n    secrets: {DB_PASSWORD: base/DB_PASSWORD}\n  child:\n    extends: base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	d := &editData{original: "child", a: &app{reg: plugins.NewRegistry(nil), cfg: cfg, stderr: io.Discard}}
	if err := d.Save(ui.EditDraft{Name: "child", Changes: map[string]string{"env.DB_PASSWORD": ""}}); err != nil {
		t.Fatal(err)
	}
	if cfg, err = config.Load(path); err != nil {
		t.Fatal(err)
	}
	_, child, _ := cfg.Resolve("child")
	value, set := child["env.DB_PASSWORD"]
	if !set || value != "" || child["secrets.DB_PASSWORD"] != "" {
		t.Errorf("child = %v", child)
	}
	if got := cfg.Contexts["base"].Settings["secrets.DB_PASSWORD"]; got != "base/DB_PASSWORD" {
		t.Errorf("the parent's secret is now %q", got)
	}
}
