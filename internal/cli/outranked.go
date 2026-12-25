package cli

import (
	"slices"

	"github.com/loosilo/contextswitch/internal/plugins"
)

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
