package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/spf13/cobra"
)

func (a *app) doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use: "doctor", Short: "Check shell setup, AWS CLI v2, SSO sign-ins and kubectl",
		Long: `Check the binary on PATH, the function in this shell, the rc line, AWS CLI v2,
SSO token expiry and kubectl. Print the report and repair commands to stdout.
Nothing is changed or signed in. Exit status is 0 when all checks pass,
1 when anything is missing.`,
		Example: "  coswitch doctor",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			failed := false
			for _, check := range a.doctorChecks(cmd.Context()) {
				ok, description, fix := check()
				if ok {
					fmt.Fprintln(a.stdout, "ok  "+description)
					continue
				}
				failed = true
				fmt.Fprintln(a.stdout, "!   "+description)
				if fix != "" {
					fmt.Fprintln(a.stdout, "    run: "+fix)
				}
			}
			if failed {
				return exitError(1)
			}
			return nil
		},
	}
}

func (a *app) doctorChecks(ctx context.Context) []func() (bool, string, string) {
	checks := []func() (bool, string, string){
		func() (bool, string, string) {
			path := config.DefaultPath(a.home)
			cfg, err := config.Load(path)
			if err != nil {
				return false, fmt.Sprintf("contexts file %s: %s", a.short(path), a.shortValue(err.Error())), "${EDITOR:-vi} " + terminal.Quote(path)
			}
			if !cfg.Exists {
				description := "contexts file missing: " + a.short(path)
				fix := "coswitch init"
				if os.Getenv("COSWITCH_CONFIG") != "" {
					description += " (from COSWITCH_CONFIG)"
					fix = "mkdir -p " + terminal.Quote(filepath.Dir(path)) + " && ${EDITOR:-vi} " + terminal.Quote(path)
				} else if _, err := os.Readlink(filepath.Join(config.Dir(a.home), "config.yaml")); err == nil {
					description += " (saved link; restore your dotfiles or create this file)"
					fix = "mkdir -p " + terminal.Quote(filepath.Dir(path)) + " && ${EDITOR:-vi} " + terminal.Quote(path)
				}
				return false, description, fix
			}
			return true, "contexts read from " + a.short(path), ""
		},
		func() (bool, string, string) { exe, err := os.Executable(); return binaryCheck(exe, err) },
		a.functionCheck,
		a.rcCheck,
		func() (bool, string, string) { return toolCheck(ctx, "aws", "--version") },
		func() (bool, string, string) { return toolCheck(ctx, "kubectl", "version", "--client") },
	}
	cfg, err := aws.Load(a.home)
	if err != nil {
		return append(checks, func() (bool, string, string) {
			return false, fmt.Sprintf("read AWS config: %v", err), "${EDITOR:-vi} " + terminal.Quote(aws.ConfigPath(a.home))
		})
	}
	logins := map[string]string{}
	labels := map[string]string{}
	for name := range cfg.Sessions {
		logins[name] = "aws sso login --sso-session " + terminal.Quote(name)
		labels[name] = "SSO session " + name
	}
	for _, name := range cfg.Order {
		p := cfg.Profiles[name]
		if p.Session == "" && p.StartURL != "" {
			if _, exists := logins[p.StartURL]; !exists {
				logins[p.StartURL] = "aws sso login --profile " + terminal.Quote(name)
				labels[p.StartURL] = "SSO profile " + name
			}
		}
	}
	checks = append(checks, func() (bool, string, string) {
		if len(logins) == 0 {
			return false, "no AWS SSO sessions configured", "aws configure sso"
		}
		return true, "AWS SSO sessions configured", ""
	})
	names := make([]string, 0, len(logins))
	for key := range logins {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		checks = append(checks, func() (bool, string, string) { return tokenCheck(a.home, key, labels[key], logins[key], time.Now()) })
	}
	return checks
}

func binaryCheck(exe string, exeErr error) (bool, string, string) {
	if exeErr != nil {
		return false, "cannot locate the running coswitch binary; locate your installed binary and add its directory to PATH", ""
	}
	fix := "export PATH=" + terminal.Quote(filepath.Dir(exe)) + `:"$PATH"`
	binary, err := exec.LookPath("coswitch")
	if err != nil {
		return false, "cannot find the coswitch binary on PATH", fix
	}
	current, err := os.Stat(exe)
	if err != nil {
		return false, "cannot read the running coswitch binary; check its installation", ""
	}
	found, err := os.Stat(binary)
	if err != nil || !os.SameFile(current, found) {
		return false, "PATH resolves coswitch to a different binary: " + binary, fix
	}
	return true, "coswitch binary on PATH: " + binary, ""
}

func (a *app) functionCheck() (bool, string, string) {
	shell, err := shellName()
	if err != nil {
		return false, err.Error(), "export SHELL=/bin/zsh"
	}
	if os.Getenv("COSWITCH_SHELL") == shell {
		return true, "coswitch function loaded in this shell", ""
	}
	description := "coswitch function is not loaded in this shell"
	fix := `eval "$(coswitch init ` + shell + `)"`
	raw, err := os.ReadFile(a.rcPath(shell))
	present, _ := initLineCounts(raw, shell, a.home)
	if shell == "bash" && err == nil && present > 0 && !a.bashSourcesRC() {
		profile := a.bashLoginPath()
		description += "; bash login shells read " + a.short(profile) + ", which must source ~/.bashrc"
		fix = `printf '%s\n' '[ -r "$HOME/.bashrc" ] && . "$HOME/.bashrc"' >> ` + terminal.Quote(profile) + ` && . "$HOME/.bashrc"`
	}
	return false, description, fix
}

func (a *app) bashLoginPath() string {
	for _, name := range []string{".bash_profile", ".bash_login", ".profile"} {
		path := filepath.Join(a.home, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return filepath.Join(a.home, ".bash_profile")
}

func (a *app) rcCheck() (bool, string, string) {
	shell, err := shellName()
	if err != nil {
		return false, err.Error(), "export SHELL=/bin/zsh"
	}
	path := a.rcPath(shell)
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Sprintf("read %s: %v", a.short(path), err), "${EDITOR:-vi} " + terminal.Quote(path)
	}
	if _, linkErr := os.Lstat(path); linkErr == nil && os.IsNotExist(err) {
		return false, path + ": dangling rc symlink", "${EDITOR:-vi} " + terminal.Quote(path)
	}
	count, managed := initLineCounts(raw, shell, a.home)
	switch count {
	case 0:
		return false, a.short(path) + ": missing the coswitch line", "coswitch init"
	case 1:
		return true, a.short(path) + ": has the coswitch line", ""
	default:
		fix := "coswitch init --uninstall && coswitch init"
		if count-managed > 1 {
			fix = "${EDITOR:-vi} " + terminal.Quote(path)
		}
		return false, fmt.Sprintf("%s: has %d coswitch lines", a.short(path), count), fix
	}
}

func toolCheck(ctx context.Context, name string, args ...string) (bool, string, string) {
	const limit = 5 * time.Second
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second // a child of a killed wrapper keeps the output open
	out, err := cmd.CombinedOutput()
	ok := err == nil
	if name == "aws" {
		ok = ok && strings.HasPrefix(strings.TrimSpace(string(out)), "aws-cli/2.")
	}
	if ok {
		return true, name + ": " + strings.Join(strings.Fields(string(out)), " "), ""
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		run := name + " " + strings.Join(args, " ")
		return false, fmt.Sprintf("%s: `%s` timed out after %.0f seconds; a first start can be slow, so run coswitch doctor again", name, run, limit.Seconds()), "time " + run
	}
	description := name + ": missing or unusable"
	if name == "aws" {
		description += " (requires AWS CLI v2)"
	}
	return false, description, installTool(name)
}

func tokenCheck(home, key, label, fix string, now time.Time) (bool, string, string) {
	token := aws.ReadToken(home, key)
	if token == nil {
		return false, label + ": no cached token", fix
	}
	expiry := token.Expiry()
	description := label + ": token expiry is unreadable"
	if !expiry.IsZero() {
		if now.Before(expiry) {
			description = label + ": token expires in " + tokenDuration(expiry.Sub(now))
		} else {
			description = label + ": token expired " + tokenDuration(now.Sub(expiry)) + " ago"
		}
	}
	return token.AccessToken != "" && now.Before(expiry), description, fix
}

func tokenDuration(d time.Duration) string {
	if days := int(d.Hours() / 24); days > 0 {
		if days == 1 {
			return "1 day"
		}
		return fmt.Sprintf("%d days", days)
	}
	if d < time.Minute {
		return "less than a minute"
	}
	return human(d)
}

func installTool(name string) string {
	if runtime.GOOS == "darwin" {
		if name == "aws" {
			name = "awscli"
		}
		return "brew install " + name
	}
	if name == "kubectl" {
		return `curl -fLO "https://dl.k8s.io/release/$(curl -fsSL https://dl.k8s.io/release/stable.txt)/bin/linux/$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')/kubectl" && mkdir -p "$HOME/.local/bin" && install -m 755 kubectl "$HOME/.local/bin/kubectl" && export PATH="$HOME/.local/bin:$PATH"`
	}
	return `curl -fLo /tmp/coswitch-awscliv2.zip "https://awscli.amazonaws.com/awscli-exe-linux-$(uname -m).zip" && unzip /tmp/coswitch-awscliv2.zip -d /tmp/coswitch-awscli && /tmp/coswitch-awscli/aws/install --install-dir "$HOME/.local/aws-cli" --bin-dir "$HOME/.local/bin" && export PATH="$HOME/.local/bin:$PATH"`
}
