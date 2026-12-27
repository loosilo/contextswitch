package terminal

import (
	"maps"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
)

// Variables is the lane of the variables a context sets, the secret ones included: a variable is
// switched with the others whether its value is in the file or in the keychain.
const Variables = "variables"

// lanes is what each plugin's settings are called as a lane, where that is not the plugin's name, and each
// setting that is a lane of its own.
var lanes = map[string]string{"env": Variables, "secrets": Variables}

// NameLane says that the settings of a plugin, or one setting, are switched as the lane named.
func NameLane(of, lane string) { lanes[of] = lane }

// empties are the settings that can be set to nothing, which is another thing than leaving them out.
var empties = map[string]bool{}

// NameEmpty says that a setting can be set to nothing. Any variable can.
func NameEmpty(setting string) { empties[setting] = true }

func canBeEmpty(setting string) bool { return empties[setting] || LaneOfSetting(setting) == Variables }

// LaneOfSetting says which lane a setting belongs to.
func LaneOfSetting(key string) string {
	if lane, own := lanes[key]; own {
		return lane
	}
	plugin, _, _ := strings.Cut(key, ".")
	if lane, named := lanes[plugin]; named {
		return lane
	}
	return plugin
}

// WithoutLane returns f with the lane back at its context's values. Frames in the back stack share maps with
// the one being replaced, so it copies them.
func (f Frame) WithoutLane(lane string) Frame {
	set := map[string]string{}
	for k, v := range f.Set {
		if LaneOfSetting(k) != lane {
			set[k] = v
		}
	}
	f.Set = set
	f.Lanes, f.Edited = maps.Clone(f.Lanes), maps.Clone(f.Edited)
	delete(f.Lanes, lane)
	delete(f.Edited, lane)
	if lane == Variables {
		f.Over = nil
	}
	return f
}

// EditedHere returns f with a lane marked as changed by hand. Where it was taken from is remembered until the
// lane is put back: the rest of it is still that context's.
func (f Frame) EditedHere(lane string) Frame {
	if from := f.Lanes[lane]; from != "" {
		f.Lanes, f.Edited = maps.Clone(f.Lanes), maps.Clone(f.Edited)
		if f.Edited == nil {
			f.Edited = map[string]string{}
		}
		delete(f.Lanes, lane)
		f.Edited[lane] = from
	}
	return f
}

// Settled returns f without the marks of lanes that have no change left in them.
func (f Frame) Settled() Frame {
	f.Edited = maps.Clone(f.Edited)
	maps.DeleteFunc(f.Edited, func(lane, _ string) bool {
		for k := range f.Set {
			if LaneOfSetting(k) == lane {
				return false
			}
		}
		return true
	})
	return f
}

// Absent, as a change of a setting, takes it out: a variable can be set to nothing, which is another thing.
const Absent = "\x00"

// WithLane returns f with the lane's settings taken from want, recorded as changes where they differ from
// the context's own saved settings. source is the context want came from, "" when it was typed.
func (f Frame) WithLane(lane string, want, saved map[string]string, source string) Frame {
	f = f.WithoutLane(lane)
	keys := map[string]bool{}
	for k := range want {
		keys[k] = true
	}
	for k := range saved {
		keys[k] = true
	}
	for k := range keys {
		if LaneOfSetting(k) == lane && differs(k, want, saved) {
			f.Set[k] = want[k]
			if _, has := want[k]; !has && canBeEmpty(k) {
				f.Set[k] = Absent
			}
		}
	}
	if source != "" && source != f.Context {
		if f.Lanes == nil {
			f.Lanes = map[string]string{}
		}
		f.Lanes[lane] = source
	}
	return f
}

func differs(k string, a, b map[string]string) bool {
	one, has := a[k]
	other, had := b[k]
	return one != other || has != had && canBeEmpty(k)
}

// LaneSource says where a lane's value comes from: "context", "other" (a context it was taken from,
// named) or "hand".
func (f Frame) LaneSource(lane string) (kind, from string) {
	if from = f.Lanes[lane]; from != "" {
		return "other", from
	}
	for k := range f.Set {
		if LaneOfSetting(k) == lane {
			return "hand", ""
		}
	}
	return "context", f.Context
}

// SameSelection reports whether the frames ask for the same context, overrides and lane sources.
func (f Frame) SameSelection(other Frame) bool {
	return f.Context == other.Context && maps.Equal(f.Set, other.Set) && maps.Equal(f.Lanes, other.Lanes) && maps.Equal(f.Over, other.Over)
}

// SettingsWithOverrides copies the saved settings and applies this frame's overrides. A variable set
// here wins, over a secret too. A lane taken from another context says both which it has and which not.
func (f Frame) SettingsWithOverrides(saved map[string]string) map[string]string {
	settings := make(map[string]string, len(saved))
	maps.Copy(settings, saved)
	for k, v := range f.Set {
		if settings[k] = v; v == Absent {
			delete(settings, k)
		}
	}
	for k, v := range f.Set {
		if v == Absent {
			continue
		}
		if name, ok := strings.CutPrefix(k, "env."); ok {
			if _, said := f.Set["secrets."+name]; !said && saved["secrets."+name] != "" {
				config.PlainOver(settings, name)
			}
		} else if name, ok := strings.CutPrefix(k, "secrets."); ok {
			if _, said := f.Set["env."+name]; !said {
				delete(settings, "env."+name)
			}
		}
	}
	// A secret that came with a lane is not among the saved ones, so what was typed over it is remembered.
	for name := range f.Over {
		if _, ok := settings["env."+name]; ok {
			config.PlainOver(settings, name)
		}
	}
	return settings
}
