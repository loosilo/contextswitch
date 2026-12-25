package cli

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
)

func TestDoctorReportsMissingSetupWithoutConfig(t *testing.T) {
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AWS_CONFIG_FILE", t.TempDir()+"/missing")
	var out bytes.Buffer
	a := &app{home: t.TempDir(), stdout: &out, stderr: &out, reg: plugins.NewRegistry(nil)}
	root := a.commands()
	root.SetArgs([]string{"doctor"})
	if err := root.Execute(); err == nil {
		t.Fatal("doctor passed with missing prerequisites")
	}
	for _, want := range []string{"binary", "function", "coswitch init"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out.String())
		}
	}
	for _, unused := range []string{"aws", "kubectl"} { // nothing here uses either
		if strings.Contains(out.String(), unused) {
			t.Fatalf("doctor speaks of %s: %s", unused, out.String())
		}
	}
	if entries, _ := os.ReadDir(a.home); len(entries) != 0 {
		t.Fatal("doctor wrote files")
	}
}

func TestDoctorChecksLegacySSOProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", home+"/config")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("SHELL", "/bin/bash")
	if err := os.WriteFile(home+"/config", []byte("[profile it's my account]\nsso_start_url = https://example.awsapps.com/start\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := &app{home: home, stdout: &out, stderr: &out, reg: plugins.NewRegistry(nil)}
	cmd := a.commands()
	cmd.SetArgs([]string{"doctor"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(out.String(), `aws sso login --profile 'it'\''s my account'`) || strings.Contains(out.String(), "run: aws configure sso") {
		t.Fatalf("%v: %s", err, out.String())
	}
}

func TestDoctorReportGoesToStdout(t *testing.T) {
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AWS_CONFIG_FILE", t.TempDir()+"/missing")
	var out, diagnostics bytes.Buffer
	a := &app{home: t.TempDir(), stdout: &out, stderr: &diagnostics, reg: plugins.NewRegistry(nil)}
	cmd := a.commands()
	cmd.SetArgs([]string{"doctor"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("missing setup passed")
	}
	if !strings.Contains(out.String(), "binary") || diagnostics.Len() != 0 {
		t.Fatalf("stdout=%q stderr=%q", out.String(), diagnostics.String())
	}
}

func TestDoctorExplainsBashLoginStartup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AWS_CONFIG_FILE", home+"/missing")
	if err := os.WriteFile(home+"/.bashrc", []byte(initLine("bash")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := &app{home: home, stdout: &out, stderr: &out, reg: plugins.NewRegistry(nil)}
	cmd := a.commands()
	cmd.SetArgs([]string{"doctor"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("missing setup passed")
	}
	for _, want := range []string{"bash login shells", ".bash_profile", "has the coswitch line"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q: %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "1 times") {
		t.Fatal("singular count is ungrammatical")
	}
}

func TestBinaryCheckWithoutExecutableOmitsUnusableRepair(t *testing.T) {
	ok, description, fix := binaryCheck("", fmt.Errorf("executable unavailable"))
	if ok || fix != "" || !strings.Contains(description, "add its directory to PATH") {
		t.Fatalf("%v %q %q", ok, description, fix)
	}
}

func TestDoctorRCLineCounts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("COSWITCH_SHELL", "")
	a := &app{reg: plugins.NewRegistry(nil), home: home}
	for _, count := range []int{0, 1, 2} {
		if err := os.WriteFile(home+"/.bashrc", []byte(strings.Repeat(initLine("bash")+"\r\n", count)), 0600); err != nil {
			t.Fatal(err)
		}
		ok, description, fix := a.rcCheck()
		if ok != (count == 1) {
			t.Fatalf("count %d: %v %s", count, ok, description)
		}
		if count == 1 && (!strings.Contains(description, "has the coswitch line") || fix != "") {
			t.Fatalf("%s: %s", description, fix)
		}
		if count == 2 && (!strings.Contains(description, "2 coswitch lines") || fix != "coswitch init --uninstall && coswitch init") {
			t.Fatalf("%s: %s", description, fix)
		}
	}
}

func TestDoctorDoesNotAskForSSONobodyUses(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", home+"/missing")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("SHELL", "/bin/bash")
	var out bytes.Buffer
	a := &app{reg: plugins.NewRegistry(nil), home: home, stdout: &out, stderr: &out}
	cmd := a.doctorCmd()
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err == nil {
		t.Fatal("missing setup passed")
	}
	if strings.Contains(out.String(), "SSO session") || strings.Contains(out.String(), "configure sso") {
		t.Fatal(out.String())
	}
}

func TestDoctorTokenExpiryUsesPastAndFuture(t *testing.T) {
	now := time.Date(2030, 11, 18, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name  string
		delta time.Duration
		want  string
		valid bool
	}{
		{"expired", -17 * 24 * time.Hour, "expired 17 days ago", false},
		{"valid", 5 * time.Hour, "expires in 5h", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, ".aws", "sso", "cache")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			token := aws.Token{AccessToken: "test-only", ExpiresAt: now.Add(tt.delta).Format(time.RFC3339)}
			raw, err := json.Marshal(token)
			if err != nil {
				t.Fatal(err)
			}
			key := fmt.Sprintf("%x", sha1.Sum([]byte("acme"))) + ".json"
			if err := os.WriteFile(filepath.Join(dir, key), raw, 0600); err != nil {
				t.Fatal(err)
			}
			ok, description, _ := tokenCheck(home, "acme", "SSO session acme", "aws sso login --sso-session acme", now)
			if ok != tt.valid || !strings.Contains(description, tt.want) {
				t.Fatalf("%v: %s", ok, description)
			}
		})
	}
}

func TestDoctorMissingContextsRepairTargetsSelectedFile(t *testing.T) {
	for _, source := range []string{"default", "environment", "saved-link"} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("PATH", "/usr/bin:/bin")
			t.Setenv("COSWITCH_CONFIG", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv("AWS_CONFIG_FILE", filepath.Join(home, "no-aws"))
			path := filepath.Join(config.Dir(home), "config.yaml")
			switch source {
			case "environment":
				path = filepath.Join(home, "Orin's files", "custom.yaml")
				t.Setenv("COSWITCH_CONFIG", path)
			case "saved-link":
				path = filepath.Join(home, "Orin's dotfiles", "config.yaml")
				if err := os.MkdirAll(config.Dir(home), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path, filepath.Join(config.Dir(home), "config.yaml")); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			a := &app{home: home, stdout: &out, stderr: &out, reg: plugins.NewRegistry(nil)}
			runDoctor := func() {
				out.Reset()
				root := a.commands()
				root.SetArgs([]string{"doctor"})
				if err := root.Execute(); err == nil {
					t.Fatal("doctor passed without dependencies")
				}
			}
			runDoctor()
			lines := strings.Split(out.String(), "\n")
			fix := ""
			for i, line := range lines {
				if strings.Contains(line, "contexts file missing:") && i+1 < len(lines) {
					fix = strings.TrimPrefix(lines[i+1], "    run: ")
				}
			}
			if fix == "" {
				t.Fatalf("missing repair: %s", out.String())
			}
			if source == "default" {
				if fix != "coswitch init" {
					t.Fatalf("got %s", fix)
				}
				return
			}
			if fix == "coswitch init" {
				t.Fatalf("init cannot repair %s", source)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", fix)
			cmd.Env = append(os.Environ(), "EDITOR=/usr/bin/touch")
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("repair %s: %v\n%s", fix, err, output)
			}
			cfg, err := config.Load(path)
			if err != nil || !cfg.Exists {
				t.Fatalf("repair did not create %s: %v", path, err)
			}
			runDoctor()
			if !strings.Contains(out.String(), "ok  contexts read from "+a.short(path)) {
				t.Fatalf("repair did not fix check: %s", out.String())
			}
		})
	}
}

func TestDoctorShortensContextsPath(t *testing.T) {
	for _, exists := range []bool{false, true} {
		t.Run(fmt.Sprint(exists), func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, "dotfiles", "config.yaml")
			t.Setenv("COSWITCH_CONFIG", path)
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv("PATH", "/usr/bin:/bin")
			t.Setenv("AWS_CONFIG_FILE", filepath.Join(home, "no-aws"))
			if exists {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("contexts: {}\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			a := &app{home: home, stdout: &out, stderr: &out, reg: plugins.NewRegistry(nil)}
			cmd := a.commands()
			cmd.SetArgs([]string{"doctor"})
			if err := cmd.Execute(); err == nil {
				t.Fatal("doctor passed without setup")
			}
			want := "ok  contexts read from ~/dotfiles/config.yaml"
			if !exists {
				want = "!   contexts file missing: ~/dotfiles/config.yaml"
			}
			if !strings.Contains(out.String(), want) {
				t.Fatalf("missing shortened diagnostic: %s", out.String())
			}
		})
	}
}

func TestDoctorSaysWhenAToolTimesOut(t *testing.T) {
	bin := t.TempDir()
	// The sleep is a child, as under a wrapper script: it keeps the output open after aws is killed.
	for name, body := range map[string]string{"aws": "/bin/sleep 20\n", "kubectl": "echo ok\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	// SSO is what needs the AWS CLI, so an aws that hangs is a problem here.
	config := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(config, []byte("[sso-session acme]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", config)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	a := &app{home: t.TempDir(), stdout: &out, stderr: &out, reg: plugins.NewRegistry(nil)}
	cmd := a.commands()
	cmd.SetArgs([]string{"doctor"})
	start := time.Now()
	if err := cmd.ExecuteContext(ctx); err == nil {
		t.Fatal("doctor passed with an aws that never answers")
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("doctor waited %s for a killed tool's child", took)
	}
	want := "!   aws: `aws --version` timed out after 5 seconds; a first start can be slow, so run coswitch doctor again\n    run: time aws --version\n"
	if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "aws: missing") {
		t.Fatalf("want %q in:\n%s", want, out.String())
	}
}
