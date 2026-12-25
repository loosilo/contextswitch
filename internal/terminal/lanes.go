package terminal

import (
	"maps"
	"strings"
)

// LaneOfSetting says which lane a setting belongs to, "" for versions, git and the rest.
func LaneOfSetting(key string) string {
	switch plugin, _, _ := strings.Cut(key, "."); plugin {
	case "aws":
		return "aws"
	case "kubernetes":
		return "kubectl"
	case "env", "secrets":
		return "variables"
	}
	return ""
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
		if LaneOfSetting(k) == lane && want[k] != saved[k] {
			f.Set[k] = want[k]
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
	maps.Copy(settings, f.Set)
	return settings
}
