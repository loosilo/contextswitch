package terminal

import (
	"maps"
	"strings"
)

// Variables is the lane of the variables a context sets, the secret ones included: a variable is
// switched with the others whether its value is in the file or in the keychain.
const Variables = "variables"

// lanes is what each plugin's settings are called as a lane, where that is not the plugin's name.
var lanes = map[string]string{"env": Variables, "secrets": Variables}

// NameLane says that the settings of a plugin are switched as the lane named.
func NameLane(plugin, lane string) { lanes[plugin] = lane }

// LaneOfSetting says which lane a setting belongs to.
func LaneOfSetting(key string) string {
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
	f.Lanes = maps.Clone(f.Lanes)
	delete(f.Lanes, lane)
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
			if _, has := want[k]; !has && lane == Variables {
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
	return one != other || has != had && LaneOfSetting(k) == Variables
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
	return f.Context == other.Context && maps.Equal(f.Set, other.Set) && maps.Equal(f.Lanes, other.Lanes)
}

// SettingsWithOverrides copies the saved settings and applies this frame's overrides.
func (f Frame) SettingsWithOverrides(saved map[string]string) map[string]string {
	settings := make(map[string]string, len(saved))
	maps.Copy(settings, saved)
	for k, v := range f.Set {
		if settings[k] = v; v == Absent {
			delete(settings, k)
		}
	}
	return settings
}
