package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
)

// Discover writes one contexts file, but the init-selected file can share the AWS config
// even while COSWITCH_CONFIG selects another file for this run.
func (a *app) discoverConfigs() ([]*config.Config, error) {
	file := config.SelectedPath(a.home)
	var configs []*config.Config
	if a.cfg != nil {
		configs = append(configs, a.cfg)
		if filepath.Clean(file) == filepath.Clean(a.cfg.Path) {
			return configs, nil
		}
	}
	selected, err := config.Load(file)
	if err != nil {
		return nil, fmt.Errorf("check profiles used by %s: %w", a.short(file), err)
	}
	if selected.Exists {
		configs = append(configs, selected)
	}
	return configs, nil
}

type profileUsers map[string][]string

func (uses profileUsers) add(profile, by string) {
	if profile != "" {
		uses[profile] = append(uses[profile], by)
	}
}

func (a *app) contextProfileUsers(configs []*config.Config, removing map[string]bool) profileUsers {
	uses := profileUsers{}
	for _, cfg := range configs {
		for _, name := range cfg.Order {
			if cfg == a.cfg && removing[name] {
				continue
			}
			s := a.settingsIn(cfg, name)
			by := "context " + shellWord(name)
			for _, k := range []string{"aws.profile", "env.AWS_PROFILE", "env.AWS_DEFAULT_PROFILE"} {
				uses.add(s[k], by)
			}
		}
	}
	return uses
}

func (a *app) terminalProfiles(uses profileUsers) {
	if a.lookup == nil {
		return
	}
	for _, key := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE"} {
		profile, _ := a.lookup(key)
		uses.add(profile, "this terminal ("+key+")")
		if a.state != nil {
			base, _ := a.state.BaseLookup(a.lookup)(key)
			if base != profile {
				uses.add(base, "this terminal (previous "+key+")")
			}
		}
	}
}

// A profile outside coswitch's block may be used directly by the AWS CLI.
func (uses profileUsers) includeSources(cfg *aws.Config) {
	for _, name := range cfg.Order {
		if p := cfg.Profiles[name]; !p.Managed {
			uses.add(p.SourceProfile, "profile "+shellWord(name)+" via source_profile")
		}
	}
	for _, name := range cfg.Order {
		if len(uses[name]) == 0 {
			continue
		}
		for p := cfg.Profiles[name]; p != nil && p.SourceProfile != "" && len(uses[p.SourceProfile]) == 0; p = cfg.Profiles[p.SourceProfile] {
			uses.add(p.SourceProfile, "profile "+shellWord(p.Name)+" via source_profile")
		}
	}
}

// Only a backup identifies a removed profile's original account, session and role. Restore
// that exact name if someone still uses it and discovery verified AWS still offers the role.
func (a *app) restoreProfiles(d *discovery, configs []*config.Config) error {
	uses := a.contextProfileUsers(configs, nil)
	a.terminalProfiles(uses)
	uses.includeSources(d.aws)
	for _, c := range d.clusters {
		uses.add(c.Profile, "cluster "+c.Name)
	}
	missing := map[string]bool{}
	for name := range uses {
		if d.aws.Profiles[name] == nil {
			missing[name] = true
		}
	}
	if len(missing) == 0 {
		return nil
	}
	offered := map[string]bool{}
	for _, account := range d.accounts {
		if account.Unread {
			continue
		}
		for _, role := range account.Roles {
			offered[account.Session+"/"+account.ID+"/"+role] = true
		}
	}
	planned := map[string]*aws.Profile{}
	for _, p := range d.planned {
		planned[p.Name] = p
	}
	saved, err := a.savedAWSProfiles(d.aws.Path, missing, func(err error) {
		fmt.Fprintf(a.stderr, "warning: skipping discover backup: %s\n", a.shortValue(err.Error()))
	})
	if err != nil {
		return err
	}
	for _, p := range saved {
		if next := planned[p.Name]; next != nil {
			if next.Session != p.Session || next.AccountID != p.AccountID || next.Role != p.Role {
				return fmt.Errorf("discover found a different AWS role for missing profile %q than the one in its backup", p.Name)
			}
			continue
		}
		if offered[p.Session+"/"+p.AccountID+"/"+p.Role] {
			d.planned = append(d.planned, p)
			d.added[p.Name] = true
		}
	}
	return nil
}

func (a *app) awsProfileBackupSession(path, name string) string {
	profiles, err := a.savedAWSProfiles(path, map[string]bool{name: true}, nil)
	if err != nil || len(profiles) == 0 {
		return ""
	}
	return profiles[0].Session
}

// savedAWSProfiles finds the most recent copy of each requested managed profile.
func (a *app) savedAWSProfiles(path string, missing map[string]bool, warn func(error)) ([]*aws.Profile, error) {
	dirs, err := a.backupDirs()
	if err != nil {
		return nil, err
	}
	var profiles []*aws.Profile
	for _, dir := range dirs {
		b, err := a.readBackup(dir)
		if err != nil {
			if warn != nil {
				warn(err)
			}
			continue
		}
		if b == nil {
			continue
		}
		for _, f := range b.Files {
			if f.Path != path || f.Copy == "" {
				continue
			}
			copyPath := filepath.Join(b.dir, f.Copy)
			raw, err := os.ReadFile(copyPath)
			if err != nil {
				if warn != nil {
					warn(err)
				}
				continue
			}
			before, err := aws.Parse(copyPath, raw)
			if err != nil {
				if warn != nil {
					warn(fmt.Errorf("read %s: %w", a.short(copyPath), err))
				}
				continue
			}
			for _, name := range before.Order {
				p := before.Profiles[name]
				if !missing[name] || !p.Managed {
					continue
				}
				delete(missing, name)
				profiles = append(profiles, p)
			}
		}
		if len(missing) == 0 {
			break
		}
	}
	return profiles, nil
}
