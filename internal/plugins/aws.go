package plugins

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// overridesProfile are the variables that make at least one AWS tool act as someone other than
// AWS_PROFILE says. Setting a profile unsets the ones the terminal has; Outranking tells which.
var overridesProfile = []string{
	"AWS_DEFAULT_PROFILE", // boto3 reads it before AWS_PROFILE
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	"AWS_ACCESS_KEY", "AWS_SECRET_KEY", // the SDK for Go also reads these names for the keys
	"AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE", // the CLI, boto3 and Go take this role over the profile
	"AWS_BEARER_TOKEN_BEDROCK", // Amazon Bedrock calls use it instead of the profile
}

// Outranking is the variables of overridesProfile that a terminal has, empty ones included.
func Outranking(lookup func(string) (string, bool)) []string {
	var out []string
	for _, k := range overridesProfile {
		if _, ok := lookup(k); ok {
			out = append(out, k)
		}
	}
	return out
}

// AWS chooses the profile and region the AWS CLI and SDKs use in this terminal, and signs in to
// AWS SSO first when the profile's token has expired.
type AWS struct{}

func (AWS) Name() string  { return "aws" }
func (AWS) About() string { return "The AWS account and role, as a profile of ~/.aws/config" }
func (AWS) Part() Part    { return Part{Name: "aws", Label: "AWS", Main: "profile"} }
func (AWS) Keys() []Key {
	return []Key{
		{Name: "profile", Ask: "Which AWS role?", With: []string{"region"}, Help: "profile in ~/.aws/config; signs in to AWS SSO first when its token has expired",
			Changes: "AWS_PROFILE; unsets " + strings.Join(overridesProfile, ", "), Vars: []string{"AWS_PROFILE"}, Example: "acme-dev/AdministratorAccess"},
		{Name: "region", Label: "AWS region", Help: "region for the AWS CLI and SDKs; the profile's own when not set", Changes: "AWS_REGION, AWS_DEFAULT_REGION", Vars: []string{"AWS_REGION", "AWS_DEFAULT_REGION"}, Example: "eu-west-1"},
	}
}

func (AWS) Apply(in *Input, out *Effect) error {
	if name := in.Get("aws", "profile"); name != "" {
		cfg, err := aws.Load(in.World.Home)
		if err != nil {
			return err
		}
		p := cfg.Profiles[name]
		if p == nil {
			hint := suggest(name, cfg.Order)
			if hint == "" || in.secret("aws.profile") { // a near name tells most of the value
				hint = "."
			}
			typed := "`coswitch set aws.profile` lists the profiles to pick from"
			if len(cfg.Order) == 0 {
				typed = "`coswitch discover` adds a profile for each of your AWS SSO roles"
			}
			repair := in.repair("aws.profile", typed)
			if in.savedIn("aws.profile") != "" && in.AWSProfileBackup != nil {
				session := in.AWSProfileBackup(cfg.Path, name)
				if cfg.Sessions[session] != nil {
					discover := "coswitch discover"
					if len(cfg.Sessions) > 1 {
						discover += " --session " + terminal.Quote(session)
					}
					repair = "run `" + discover + "` to restore it if AWS still offers the role\n" + repair
				}
			}
			return fmt.Errorf("aws.profile: %s has no profile %q%s\n%s",
				tilde(cfg.Path, in.World.Home), in.Shown("aws.profile"), hint, repair)
		}
		out.Set("AWS_PROFILE", name, "aws.profile")
		for _, k := range Outranking(in.Base) {
			out.Unset(k, "aws.profile")
		}
		if key := cfg.TokenKey(p); key != "" {
			t := aws.ReadToken(in.World.Home, key)
			if t.Valid() {
				out.Note("aws.profile", "signed in, "+Hours(time.Until(t.Expiry()))+" left")
			} else {
				out.Note("aws.profile", "signs in first")
				out.Logins = append(out.Logins, login(p, in.Shown("aws.profile"), key, t))
			}
		}
		if in.Get("aws", "region") == "" {
			noteRegion(in, out, p.Region)
		}
	}
	if region := in.Get("aws", "region"); region != "" {
		out.Set("AWS_REGION", region, "aws.region")
		out.Set("AWS_DEFAULT_REGION", region, "aws.region")
	}
	return nil
}

// noteRegion names a region variable the terminal already had, which some tools would use instead
// of the profile's region. It may be there on purpose, so it is left as it is.
func noteRegion(in *Input, out *Effect, profile string) {
	for _, k := range []string{"AWS_REGION", "AWS_DEFAULT_REGION"} {
		v, _ := in.Base(k)
		if _, ours := in.Settings["env."+k]; ours || v == "" || v == profile {
			continue
		}
		why := "some tools use it, not " + profile
		if profile == "" {
			why = "the context sets no region"
		}
		out.Conflicts = append(out.Conflicts, fmt.Sprintf("%s=%s stays: %s", k, v, why))
	}
}

func (AWS) Choices(in *Input, key string) ([]Choice, error) {
	if key != "profile" {
		return nil, nil
	}
	cfg, err := aws.Load(in.World.Home)
	if err != nil {
		return nil, err
	}
	var out []Choice
	for _, name := range cfg.Order {
		p := cfg.Profiles[name]
		note := p.AccountID
		if p.Account != "" {
			note = p.Account + " " + p.AccountID
		}
		out = append(out, Choice{name, note})
	}
	return out, nil
}

func login(p *aws.Profile, shown, key string, t *aws.Token) Login {
	about := "sign in to AWS SSO " + key
	if t != nil && !t.Expiry().IsZero() {
		about += " (the token expired " + Hours(time.Since(t.Expiry())) + " ago)"
	}
	return Login{About: about, Run: func() error {
		// A refresh token renews the sign-in without a browser; the CLI does it on any call.
		if t != nil && t.RefreshToken != "" {
			if exec.Command("aws", "sts", "get-caller-identity", "--profile", p.Name).Run() == nil {
				return nil
			}
		}
		args := []string{"sso", "login", "--sso-session", p.Session}
		if p.Session == "" {
			args = []string{"sso", "login", "--profile", p.Name}
		}
		cmd := exec.Command("aws", args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			if p.Session == "" && shown != p.Name {
				return fmt.Errorf("aws sso login failed; sign in with `aws sso login --profile PROFILE`, with the value of aws.profile, then try again")
			}
			return fmt.Errorf("aws %s failed; sign in with `aws %s`, then try again", strings.Join(args[:2], " "), strings.Join(append(args[:len(args)-1:len(args)-1], terminal.Quote(args[len(args)-1])), " "))
		}
		return nil
	}}
}

// Hours is a duration in hours and minutes, as sign-ins are told: 7h59m, 12m.
func Hours(d time.Duration) string {
	d = d.Round(time.Minute)
	if d >= time.Hour {
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}

func tilde(path, home string) string {
	if home != "" && len(path) > len(home) && path[:len(home)] == home && path[len(home)] == '/' {
		return "~" + path[len(home):]
	}
	return path
}
