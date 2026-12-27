package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/loosilo/contextswitch/internal/process"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// What coswitch runs for a plugin may call coswitch. That one must not run the plugin again, or the two would
// start each other without end. So it is told whose call it is in, and there
//
//   - in any call, no plugin is applied and none is asked for its choices;
//   - in a describe, none is asked for its keys either. In the others it is told the keys that are known.
//
// What needs that is refused, and the refusal is told even when the script does not mind that coswitch failed.
// What apply starts and leaves open, a tmux server say, keeps the variable, but not its place below the coswitch
// that made the call: that is how it is known to be out of it. An older coswitch does not know that it is in a
// call: see endless.

// callVar holds the call a coswitch was started in. No setting of a plugin can take its place, since theirs
// are COSWITCH_ and capitals, and `coswitch run`, which drops those, hands it on.
const callVar = "in_coswitch_plugin"

// ownLine is callVar in what a plugin prints, when that is its whole environment.
var ownLine = regexp.MustCompile("(?m)^" + callVar + "=.*$")

type call struct {
	By     int                `json:"by"`   // the coswitch that made it
	Deep   int                `json:"deep"` // how many calls deep it is, with those that are over
	Plugin string             `json:"plugin"`
	Asked  string             `json:"asked"`          // describe, apply, choices, check or version
	Was    map[string]*string `json:"was,omitempty"`  // coswitch's own variables that the plugin's settings hide
	Keys   map[string][]Key   `json:"keys,omitempty"` // of the scripts asked so far, by their paths
}

// carried is what callVar holds, empty when that is nothing.
func carried() (c call) {
	_ = json.Unmarshal([]byte(os.Getenv(callVar)), &c) // nothing, or not coswitch's
	return c
}

// inCall is the call this coswitch was started in, nil for none.
func inCall() *call {
	if c := carried(); c.Plugin != "" {
		return &c
	}
	return nil
}

func (c call) variable() string {
	b, _ := json.Marshal(c)
	return string(b)
}

// EnterCall gives a coswitch started in a plugin's call its own variables back. The setting `config` of a
// plugin reaches its script as COSWITCH_CONFIG, which would name another contexts file to coswitch. A call that
// is over is forgotten, but for how deep it was: a script that leaves its coswitch running and ends could
// otherwise go on without end, each call outside the one before. The fifth counts as if it were not over.
func EnterCall() {
	c := inCall()
	if c == nil {
		return
	}
	if c.Deep < tooDeep && !process.Within(c.By) {
		os.Setenv(callVar, call{Deep: c.Deep}.variable())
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
	os.Setenv(callVar, c.variable())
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

// reading is set while Tab is answered: nothing of a plugin's is started then.
var reading bool

// OnlyRead refuses, from here on, to start a program of a plugin's.
func OnlyRead() { reading = true }

// cannotRun is why plugin cannot be applied or asked for its choices here, nil when it can.
func cannotRun(plugin string) error {
	if reading {
		return refusal("plugin " + plugin + " is not run while Tab is answered")
	}
	c := inCall()
	if c == nil {
		return nil
	}
	return refusal(calls(c.Plugin) + "for something that runs plugin " + plugin + ", which could go on without end; it can call what only reads, such as `coswitch list`")
}

// cannotDescribe is why plugin cannot be asked for its keys here, nil when it can.
func cannotDescribe(plugin string) error {
	if reading {
		return cannotRun(plugin)
	}
	c := inCall()
	if c == nil || c.Asked != "describe" {
		return nil
	}
	return refusal(calls(c.Plugin) + "in its describe for something that needs the keys of plugin " + plugin + ", which could go on without end; call it in apply instead")
}

// startCall tells cmd whose call it is in. keys are those known of the user's scripts, and hides are the
// variables in cmd.Env that are the plugin's settings.
func startCall(cmd *exec.Cmd, plugin, asked string, keys map[string][]Key, hides ...string) {
	c := call{By: os.Getpid(), Deep: carried().Deep + 1, Plugin: plugin, Asked: asked, Was: map[string]*string{}, Keys: keys}
	for _, name := range hides {
		if value, ok := os.LookupEnv(name); ok {
			c.Was[name] = &value
		} else {
			c.Was[name] = nil
		}
	}
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(cmd.Env, callVar+"="+c.variable())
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
	go func() { ended <- endless(cmd, done) }()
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
	return ownLine.ReplaceAll(out.Bytes(), nil), err
}

// tooDeep is how many coswitches run inside one another when a plugin goes on without end. A real one has no
// reason to start two.
const tooDeep = 5

// stopCall ends the command that startCall was told of, with all it started. What is found late is its own when it
// has the variable of this very call, or of one that a coswitch ended with it made. Others have none, or another:
// those, say, that the script which called coswitch starts meanwhile.
func stopCall(cmd *exec.Cmd) {
	var own string
	for _, v := range cmd.Env {
		if strings.HasPrefix(v, callVar+"=") {
			own = v // the last one counts
		}
	}
	process.Stop(cmd.Process.Pid, func(env []string, ended []int) bool { return within(env, own, ended) })
}

// within says whether env is that of a program in the call own, or in one that any of the processes in by made.
func within(env []string, own string, by []int) bool {
	for _, v := range env {
		if value, ok := strings.CutPrefix(v, callVar+"="); ok {
			var c call
			return v == own || json.Unmarshal([]byte(value), &c) == nil && slices.Contains(by, c.By)
		}
	}
	return false
}

// endless waits for done, and looks now and then whether plugin goes on without end: an older coswitch in it
// runs the plugin again. If so it stops the plugin with all it has started. Only coswitch counts, whatever it was
// told to do, since any other program may go as deep as it likes: make, or a script that walks folders. The plugin
// may take its time, to sign in, say, and go on without end only then, so the looks never get far apart. Once it
// has ended there is nothing to look at, even when what it left behind keeps its output open, and its number may be
// another's.
func endless(plugin *exec.Cmd, done <-chan struct{}) bool {
	known := map[string]bool{} // whether a file is coswitch: reading a large one takes a while
	isOne := func(file, args string) bool {
		if yes, ok := known[file]; ok {
			return yes
		}
		b, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrPermission) {
			// It may be coswitch when it was only asked to describe itself: that is all coswitch asks a copy.
			_, asked, _ := strings.Cut(args, "\x00")
			return asked == "describe"
		}
		if err != nil {
			return false // it may have ended
		}
		// The variable every coswitch keeps its state in. It tells one that isCoswitch does not know, too.
		known[file] = bytes.Contains(b, []byte(terminal.VarState))
		return known[file]
	}
	for wait := time.Second / 10; ; wait = min(2*wait, time.Second) {
		select {
		case <-done:
			return false
		case <-time.After(wait):
		}
		if plugin.Process.Signal(syscall.Signal(0)) != nil {
			return false
		}
		if process.Nested(plugin.Process.Pid, tooDeep, isOne) {
			stopCall(plugin)
			return true
		}
	}
}
