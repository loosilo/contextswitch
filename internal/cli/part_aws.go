package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/ui"
)

// awsPart is what coswitch knows about aws beyond its settings: the account and role behind a profile,
// how long its sign-in lasts, and the variables that make AWS tools ignore it.
type awsPart struct {
	plainPart
	a *app
}

func (w awsPart) kind() string { return "role" }

func (w awsPart) lanes(p *plan, live bool) []ui.HereLane {
	a := w.a
	var out []ui.HereLane
	if profile := p.settings["aws.profile"]; profile != "" {
		l := ui.HereLane{Label: "AWS"}
		l.Value, l.Role = a.awsShown(profile)
		if live {
			if have, _ := a.lookup("AWS_PROFILE"); have != profile {
				l.Off = true
				l.Value, l.Role = a.awsShown(have)
				l.Note = p.should(joinShown(a.awsShown(profile)), "aws.profile")
			}
			if names := a.outranked(p); len(names) > 0 {
				l.Off, l.Outranked, l.Ignored = true, names, "AWS tools may not use this profile"
				l.Fix, l.Unset = a.outrankedFix(p, names)
			}
		}
		l = p.masked("aws.profile", l)
		if left := a.signedIn(profile); left != "" && !l.Off {
			if !live && left == "signed out" {
				left = "signs in first"
			}
			l.Note = strings.TrimSpace(l.Note + "  " + left)
		}
		out = append(out, l)
	}
	if p.settings["aws.region"] != "" {
		out = append(out, a.plainLane(p, "aws.region", live))
	}
	return out
}

func (w awsPart) now() []ui.HereLane {
	profile, _ := w.a.lookup("AWS_PROFILE")
	if profile == "" {
		return nil
	}
	value, role := w.a.awsShown(profile)
	return []ui.HereLane{{Key: "aws.profile", Label: "AWS", Value: value, Role: role}}
}

func (w awsPart) value(raw config.Settings) string {
	if raw["aws.profile"] == "" {
		return "not set"
	}
	return w.a.shown(raw, "aws.profile")
}

func (w awsPart) typed(want config.Settings, value string, more []string) error {
	if len(more) > 0 {
		return fmt.Errorf("aws takes a profile only: coswitch lane aws %s", shellWord(value))
	}
	return w.plainPart.typed(want, value, nil)
}

func (w awsPart) search(raw config.Settings) string {
	return raw["aws.profile"] + " " + w.words(raw["aws.profile"])
}

func (w awsPart) words(value string) string {
	if cfg, err := aws.Load(w.a.home); err == nil { // account names are only for finding
		if p := cfg.Profiles[value]; p != nil {
			return p.Account + " " + p.AccountID + " " + p.Role + " " + p.Session
		}
	}
	return ""
}

// production is the account's name: a profile called pay can be the account payments-prod.
func (w awsPart) production(value string) string {
	if cfg, err := aws.Load(w.a.home); err == nil && cfg.Profiles[value] != nil {
		return cfg.Profiles[value].Account
	}
	return ""
}

func (w awsPart) goesTo(p *plan, l *ui.HereLane) bool {
	if l.Label == "AWS" {
		l.Value, l.Role = w.a.awsShown(l.Value)
	}
	return true
}

// switched says how long the sign-in the terminal has now lasts: the list was made before any sign-in.
func (w awsPart) switched(p *plan, lanes []ui.HereLane) {
	if p.settings["aws.profile"] == "" {
		return
	}
	for i, l := range lanes {
		if l.Label == "AWS" {
			lanes[i].Note = w.a.signedIn(p.settings["aws.profile"])
		}
	}
}

func (w awsPart) validate(key, value, shown string, _ func() ([]ui.Item, error)) error {
	if key != "aws.profile" {
		return nil
	}
	profiles, err := aws.Load(w.a.home)
	if err != nil {
		return fmt.Errorf("read AWS profiles before saving context: %w", err)
	}
	if len(profiles.Profiles) == 0 {
		return errors.New("there are no AWS profiles on this machine yet; `aws configure sso` makes one")
	}
	if profiles.Profiles[value] == nil {
		return fmt.Errorf("no AWS profile %q; choose a listed profile", shown)
	}
	return nil
}

func (w awsPart) example() string {
	cfg, err := aws.Load(w.a.home)
	if err != nil || len(cfg.Order) == 0 {
		return ""
	}
	i := slices.IndexFunc(cfg.Order, func(name string) bool { return name != "default" })
	return cfg.Order[max(i, 0)]
}

// awsShown is a profile as people know it: the account and its role when ~/.aws/config says them,
// else the profile's name.
func (a *app) awsShown(profile string) (value, role string) {
	if cfg, err := aws.Load(a.home); err == nil {
		if p := cfg.Profiles[profile]; p != nil && p.Account != "" && p.Role != "" {
			return p.Account, p.Role
		}
	}
	return profile, ""
}

// signedIn tells how long a profile's AWS SSO sign-in lasts, "" when it has none to tell.
func (a *app) signedIn(profile string) string {
	cfg, err := aws.Load(a.home)
	if err != nil || cfg.Profiles[profile] == nil {
		return ""
	}
	key := cfg.TokenKey(cfg.Profiles[profile])
	if key == "" {
		return ""
	}
	t := aws.ReadToken(a.home, key)
	if !t.Valid() {
		return "signed out"
	}
	return plugins.Hours(time.Until(t.Expiry())) + " left"
}

// outranked is the variables in this terminal that can make AWS tools act as someone other than the
// plan's aws.profile says, whoever set them: the person, or the context beside its profile.
func (a *app) outranked(p *plan) []string {
	if p.settings["aws.profile"] == "" {
		return nil
	}
	return plugins.Outranking(a.lookup)
}

// outrankedFix is what to do about names, in order: a coswitch command when AWS_PROFILE changed too,
// "" otherwise, then the variables to unset. That command sets the context's own variables again and
// drops any other, so only the context's are left to unset after it.
func (a *app) outrankedFix(p *plan, names []string) (command string, unset []string) {
	profile := p.settings["aws.profile"]
	if have, _ := a.lookup("AWS_PROFILE"); have == profile {
		return "", names
	}
	// reset is short and needs no reason, but drops what was mixed here.
	command = "coswitch reset"
	if f := p.frame; f.Context == "" || len(f.Set)+len(f.Lanes) > 0 {
		if p.sensitive("aws.profile") {
			profile = a.shown(p.raw, "aws.profile")
		}
		if profile != mask { // else there is no command to say without the secret
			command = "coswitch set aws.profile=" + shellWord(profile)
		}
	}
	for _, v := range p.vars() {
		if v.Value != nil && slices.Contains(names, v.Name) {
			unset = append(unset, v.Name)
		}
	}
	return command, unset
}
