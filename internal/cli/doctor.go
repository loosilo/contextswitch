package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/spf13/cobra"
)

func (a *app) doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use: "doctor", Short: "Check the shell setup, your plugins and the tools you use",
		Long: `Check the binary on PATH, the function in this shell, the rc line, context
references, keychain items and your own plugins. With a prompt of your own, say
what would add a context's name to it. Check the AWS CLI for SSO sign-ins, and
kubectl when a kubeconfig or a context needs it.
Print the report and repair commands to stdout, and with no contexts yet,
how to make the first. Nothing is changed or signed in.
Exit status is 0 when all checks pass, 1 when anything is missing.`,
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
			if cfg, err := config.Load(config.DefaultPath(a.home)); err == nil && cfg.Exists && len(cfg.Order) == 0 {
				fmt.Fprintln(a.stdout, "next: no contexts yet; "+a.firstContextHint())
			}
			if shell, err := shellName(); err == nil {
				if tip := a.promptTip(shell); tip != "" {
					fmt.Fprintln(a.stdout, tip)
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
	}
	for _, problem := range a.reg.Problems {
		checks = append(checks, func() (bool, string, string) {
			fix := "${EDITOR:-vi} " + terminal.Quote(problem.Path)
			if problem.Rename {
				fix = ""
			}
			return false, "plugin " + a.shortValue(problem.Error()), fix
		})
	}
	if contexts, err := config.Load(config.DefaultPath(a.home)); err == nil {
		for _, note := range contexts.Notes {
			checks = append(checks, func() (bool, string, string) { return true, a.shortValue(note.Text), "" })
		}
		read := *a
		read.cfg = contexts
		said := map[string]bool{} // once, not again for each context that extends it
		base := a.state.BaseLookup(a.lookup)
		// One mistake that other contexts inherit is said once, with all their names.
		var broken []string
		where := map[string][]string{}
		cautions := map[string]bool{}
		unstoredBy := map[string]unstored{} // by the message that was said
		say := func(message, label string) {
			if where[message] == nil {
				broken = append(broken, message)
			}
			where[message] = append(where[message], label)
		}
		checkRefs := func(label string, f terminal.Frame, raw config.Settings) {
			in, err := read.resolveSettings(f, raw, base, false)
			if err != nil {
				if u := (unstored{}); errors.As(err, &u) {
					unstoredBy[err.Error()] = u
				}
				say(err.Error(), label)
				return
			}
			if err := (plugins.Secrets{}).Apply(in, &plugins.Effect{}); err != nil {
				say(err.Error(), label)
			}
			// What is there but may not do what it says, with its references filled in.
			for _, key := range sortedKeys(in.Settings) {
				plugin, setting, _ := strings.Cut(key, ".")
				if c, ok := a.reg.Get(plugin).(plugins.Cautioner); ok {
					if why := c.Caution(in, setting); why != "" {
						cautions[plugin+": "+why] = true
						say(plugin+": "+why, label)
					}
				}
			}
		}
		for _, name := range contexts.Order {
			_, s, err := contexts.Resolve(name)
			if err != nil {
				continue
			}
			checkRefs(name, terminal.Frame{Context: name}, s)
			in := &plugins.Input{Settings: s, World: a.world, Base: base, Secret: func(key string) bool { return a.sensitive(s, key) }}
			for _, key := range sortedKeys(s) {
				plugin, setting, _ := strings.Cut(key, ".")
				c, ok := a.reg.Get(plugin).(plugins.Checker)
				if !ok || len(config.Refs(s[key])) > 0 {
					continue
				}
				if why := plugin + ": " + s[key]; !said[why] {
					said[why] = true
					if why := c.Missing(in, setting); why != "" {
						checks = append(checks, func() (bool, string, string) { return false, "context " + name + ": " + why, "" })
					}
				}
			}
		}
		if a.state != nil && len(a.state.Set) > 0 {
			f := a.state.Frame
			checkRefs("this terminal ("+describe(f)+")", f, read.rawSettings(f))
		}
		for _, message := range broken {
			names := where[message]
			// The terminal repeats its context's mistake: the context's line says it.
			if n := len(names); n > 1 && strings.HasPrefix(names[n-1], "this terminal (") {
				names = names[:n-1]
			}
			shown, fix := message, ""
			if u, ok := unstoredBy[message]; ok {
				shown, fix = u.err.Error(), u.command
			}
			line := strings.Join(names, ", ") + ": " + shown
			switch {
			case strings.HasPrefix(line, "this terminal ("):
			case len(names) > 1:
				line = "contexts " + line
			default:
				line = "context " + line
			}
			if cautions[message] && a.width > 4 { // a sentence, not to be broken inside a word
				line = strings.ReplaceAll(wrapWords(line, a.width-4), "\n", "\n    ")
			}
			checks = append(checks, func() (bool, string, string) { return false, line, fix })
		}
	}
	cfg, err := aws.Load(a.home)
	kubes := a.kubeContexts()
	// Only what runs the AWS CLI needs it: SSO sign-ins and discover need version 2, and an EKS
	// cluster's sign-in runs whichever version there is. A profile with keys switches without it.
	needsV2 := err != nil || usesSSO(cfg)
	signsIn := awsContext(kubes)
	needsKubectl := len(kubes.Order) > 0
	if contexts, err := config.Load(config.DefaultPath(a.home)); err == nil {
		for _, c := range contexts.Contexts {
			for key := range c.Settings {
				needsKubectl = needsKubectl || strings.HasPrefix(key, "kubernetes.")
			}
		}
	}
	// A tool nothing here needs is not spoken of.
	switch {
	case needsV2:
		checks = append(checks, func() (bool, string, string) { return toolCheck(ctx, "aws", "--version") })
	case signsIn != "":
		checks = append(checks, func() (bool, string, string) { return signInCheck(ctx, signsIn) })
	}
	if needsKubectl {
		checks = append(checks, func() (bool, string, string) { return toolCheck(ctx, "kubectl", "version", "--client") })
	}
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
	// SSO is only spoken of to someone whose AWS config uses it.
	broken := false
	for _, name := range cfg.Order {
		session := cfg.Profiles[name].Session
		if session == "" || cfg.Sessions[session] != nil {
			continue
		}
		broken = true
		checks = append(checks, func() (bool, string, string) {
			return false, fmt.Sprintf("AWS profile %s uses SSO session %s, which %s does not define", name, session, a.short(cfg.Path)), "aws configure sso-session"
		})
	}
	switch {
	case len(logins) > 0:
		checks = append(checks, func() (bool, string, string) { return true, "AWS SSO sessions configured", "" })
	case !broken && len(cfg.Order) > 0:
		checks = append(checks, func() (bool, string, string) {
			n := len(cfg.Order)
			var files []string
			if slices.ContainsFunc(cfg.Order, func(name string) bool { return !cfg.Profiles[name].CredentialsOnly }) {
				files = append(files, a.short(cfg.Path))
			}
			if slices.ContainsFunc(cfg.Order, func(name string) bool { return cfg.Profiles[name].CredentialsOnly }) {
				files = append(files, a.short(aws.CredentialsPath(a.home)))
			}
			return true, fmt.Sprintf("%d AWS %s in %s", n, plural(n, "profile", "profiles"), strings.Join(files, " and ")), ""
		})
	}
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

func installed(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func usesSSO(cfg *aws.Config) bool {
	for _, p := range cfg.Profiles {
		if p.Session != "" || p.StartURL != "" {
			return true
		}
	}
	return len(cfg.Sessions) > 0
}

// awsContext is the first kube context whose user runs plain `aws`, as an EKS cluster's does, or
// "". An aws named by path is left to kubectl: doctor starts nothing because a kubeconfig says so.
func awsContext(files kube.Files) string {
	for _, name := range files.Order {
		run, _ := files.Users[files.Contexts[name].User]["exec"].(map[string]any)
		if run["command"] == "aws" {
			return name
		}
	}
	return ""
}

// signInCheck runs the aws that cluster sign-ins run. Any version can sign in.
func signInCheck(ctx context.Context, kubeContext string) (bool, string, string) {
	ctx, cancel := context.WithTimeout(ctx, toolLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "aws", "--version")
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err == nil {
		return true, "aws: " + strings.Join(strings.Fields(string(out)), " "), ""
	}
	fix := "aws --version"
	if !installed("aws") {
		fix = installTool("aws")
	}
	return false, "aws: missing or unusable; kube context " + kubeContext + " signs in with it", fix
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

// toolLimit is how long doctor waits for a tool to say its version.
const toolLimit = 5 * time.Second

func toolCheck(ctx context.Context, name string, args ...string) (bool, string, string) {
	ctx, cancel := context.WithTimeout(ctx, toolLimit)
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
		return false, fmt.Sprintf("%s: `%s` timed out after %.0f seconds; a first start can be slow, so run coswitch doctor again", name, run, toolLimit.Seconds()), "time " + run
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
