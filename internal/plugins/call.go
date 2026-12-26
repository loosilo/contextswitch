package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/process"
)

// What coswitch runs for a plugin may call coswitch. That one must not run the plugin again, or the two would
// start each other without end. So it is told whose call it is in, and there
//
//   - in any call, no plugin is applied and none is asked for its choices;
//   - in a describe, none is asked for its keys either. In the others it is told the keys that are known.
//
// What needs that is refused, and the refusal is told even when the script does not mind that coswitch failed.
// An older coswitch does not know that it is in a call: see endless.

// callVar holds the call a coswitch was started in. No setting of a plugin can take its place, since theirs
// are COSWITCH_ and capitals, and `coswitch run`, which drops those, hands it on.
const callVar = "in_coswitch_plugin"

type call struct {
	Plugin string             `json:"plugin"`
	Asked  string             `json:"asked"`          // describe, apply, choices or check
	Was    map[string]*string `json:"was,omitempty"`  // coswitch's own variables that the plugin's settings hide
	Keys   map[string][]Key   `json:"keys,omitempty"` // of the scripts asked so far, by their paths
}

// inCall is the call this coswitch was started in, nil for none.
func inCall() *call {
	c := &call{}
	if json.Unmarshal([]byte(os.Getenv(callVar)), c) != nil || c.Plugin == "" {
		return nil
	}
	return c
}

// EnterCall gives a coswitch started in a plugin's call its own variables back. The setting `config` of a
// plugin reaches its script as COSWITCH_CONFIG, which would name another contexts file to coswitch.
func EnterCall() {
	c := inCall()
	if c == nil {
		return
	}
	for name, value := range c.Was {
		if value == nil {
			os.Unsetenv(name)
		} else {
			os.Setenv(name, *value)
		}
	}
	c.Was = nil
	b, _ := json.Marshal(c)
	os.Setenv(callVar, string(b))
}

// refusal is why a plugin's call to coswitch cannot be answered. It is one line that begins with calls.
type refusal string

func (r refusal) Error() string { return string(r) }

// stopped is the refusal of a plugin that went on without end.
type stopped struct{ refusal }

func (s stopped) Unwrap() error { return s.refusal }

func calls(plugin string) string { return "plugin " + plugin + " called coswitch " }

// CannotSwitch is why this coswitch cannot change the terminal, nil when no plugin called it.
func CannotSwitch() error {
	c := inCall()
	if c == nil {
		return nil
	}
	return refusal(calls(c.Plugin) + "to change the terminal, which a plugin cannot do: its apply prints the variables to set")
}

// cannotRun is why plugin cannot be applied or asked for its choices here, nil when it can.
func cannotRun(plugin string) error {
	c := inCall()
	if c == nil {
		return nil
	}
	return refusal(calls(c.Plugin) + "for something that runs plugin " + plugin + ", which could go on without end; it can call what only reads, such as `coswitch list`")
}

// cannotDescribe is why plugin cannot be asked for its keys here, nil when it can.
func cannotDescribe(plugin string) error {
	c := inCall()
	if c == nil || c.Asked != "describe" {
		return nil
	}
	return refusal(calls(c.Plugin) + "in its describe for something that needs the keys of plugin " + plugin + ", which could go on without end; call it in apply instead")
}

// startCall tells cmd whose call it is in. keys are those known of the user's scripts, and hides are the
// variables in cmd.Env that are the plugin's settings.
func startCall(cmd *exec.Cmd, plugin, asked string, keys map[string][]Key, hides ...string) {
	c := call{Plugin: plugin, Asked: asked, Was: map[string]*string{}, Keys: keys}
	for _, name := range hides {
		if value, ok := os.LookupEnv(name); ok {
			c.Was[name] = &value
		} else {
			c.Was[name] = nil
		}
	}
	b, _ := json.Marshal(c)
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(cmd.Env, callVar+"="+string(b))
}

// answer runs a command that startCall was told of, and returns what it prints. The error is a refusal when a
// coswitch it called refused, or when it had to be stopped.
func answer(cmd *exec.Cmd, plugin string) ([]byte, error) {
	var out, said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &said
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done, ended := make(chan struct{}), make(chan bool)
	go func() { ended <- endless(cmd.Process.Pid, done) }()
	err := cmd.Wait()
	close(done)
	if <-ended {
		return nil, stopped{refusal(fmt.Sprintf("plugin %s (%s) was stopped: it started itself again and again, as an older coswitch does, or a script that calls one", plugin, cmd.Path))}
	}
	for _, line := range strings.Split(said.String(), "\n") {
		if _, why, ok := strings.Cut(line, calls(plugin)); ok {
			return nil, refusal(calls(plugin) + why)
		}
	}
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		exited.Stderr = said.Bytes()
	}
	return out.Bytes(), err
}

// tooDeep is how many times one command, with the same arguments, runs inside itself when a plugin goes on
// without end. A real one has no reason to do so twice.
const tooDeep = 5

// endless waits for done, and looks now and then whether the call pid goes on without end. An older coswitch
// in it runs the plugin again, and may be a copy that isCoswitch cannot tell: so what counts is a command
// inside itself. If so it stops the call with all it has started. A plugin may take its time, to sign in, say.
// The looks are further and further apart, so that a long call costs nothing.
func endless(pid int, done <-chan struct{}) bool {
	for wait := time.Second / 10; ; wait *= 2 {
		select {
		case <-done:
			return false
		case <-time.After(wait):
		}
		if process.Repeats(pid) >= tooDeep {
			process.Stop(pid)
			return true
		}
	}
}
