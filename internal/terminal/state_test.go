package terminal

import (
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func str(s string) *string { return &s }

// env is a terminal's variables; apply runs changes on it as the shell would.
type env map[string]string

func (e env) lookup(k string) (string, bool) { v, ok := e[k]; return v, ok }
func (e env) getenv(k string) string         { return e[k] }
func (e env) apply(changes []Change) {
	for _, c := range changes {
		if c.New == nil {
			delete(e, c.Name)
		} else {
			e[c.Name] = *c.New
		}
	}
}

func TestOffPutsEverythingBack(t *testing.T) {
	e := env{"PATH": "/usr/bin:/bin", "AWS_PROFILE": "mine", "KEEP": "x"}
	s := Load(e.getenv)
	s.Push(Frame{Context: "dev"})
	e.apply(s.Apply([]Var{{Name: "AWS_PROFILE", Value: str("dev")}, {Name: "TOKEN", Value: str("s3cret"), Secret: true}},
		[]Dir{{Path: "/py/bin"}}, e.lookup))
	if e["AWS_PROFILE"] != "dev" || e["TOKEN"] != "s3cret" || e["PATH"] != "/py/bin:/usr/bin:/bin" || e[VarPrompt] != "dev" {
		t.Fatalf("after use: %v", e)
	}
	if strings.Contains(e[VarState], "s3cret") {
		t.Fatal("the state holds a secret")
	}

	s = Load(e.getenv)
	s.Frame, s.Back = Frame{}, nil
	e.apply(s.Apply(nil, nil, e.lookup))
	want := env{"PATH": "/usr/bin:/bin", "AWS_PROFILE": "mine", "KEEP": "x"}
	if len(e) != len(want) {
		t.Fatalf("after off: %v", e)
	}
	for k, v := range want {
		if e[k] != v {
			t.Errorf("after off, %s = %q, want %q", k, e[k], v)
		}
	}
}

func TestOnlyChangesAreReported(t *testing.T) {
	e := env{"PATH": "/bin"}
	s := Load(e.getenv)
	s.Push(Frame{Context: "dev"})
	e.apply(s.Apply([]Var{{Name: "A", Value: str("1")}, {Name: "B", Value: str("2")}}, nil, e.lookup))
	s = Load(e.getenv)
	s.Push(Frame{Context: "dev", Set: map[string]string{"x.y": "z"}})
	var names []string
	for _, c := range s.Apply([]Var{{Name: "A", Value: str("1")}, {Name: "B", Value: str("3")}}, nil, e.lookup) {
		if !c.Internal {
			names = append(names, c.Name)
		}
	}
	if strings.Join(names, ",") != "B" {
		t.Errorf("changes = %v, want just B", names)
	}
}

func TestDrift(t *testing.T) {
	e := env{"PATH": "/bin"}
	s := Load(e.getenv)
	s.Push(Frame{Context: "dev"})
	e.apply(s.Apply([]Var{{Name: "A", Value: str("1")}, {Name: "S", Value: str("x"), Secret: true}}, []Dir{{Path: "/py"}}, e.lookup))
	s = Load(e.getenv)
	if d := s.Drift(e.lookup); len(d) != 0 {
		t.Fatalf("drift right after a switch: %v", d)
	}
	e["A"], e["S"], e["PATH"] = "2", "y", "/other:/py:/bin"
	if d := strings.Join(s.Drift(e.lookup), ","); d != "A,S,PATH" {
		t.Errorf("drift = %s", d)
	}
}

func TestBackRestoresTheFrame(t *testing.T) {
	s := &State{}
	s.Push(Frame{Context: "a"})
	s.Push(Frame{Context: "a", Set: map[string]string{"kubernetes.namespace": "x"}})
	if s.Prompt() != "a*" {
		t.Errorf("prompt = %q", s.Prompt())
	}
	if !s.Pop() || s.Context != "a" || len(s.Set) != 0 {
		t.Errorf("after back: %+v", s.Frame)
	}
}

func TestCodeQuotesForTheShell(t *testing.T) {
	v := `it's $HOME; "quoted" ` + "`cmd`"
	code := Code([]Change{{Name: "X", New: &v}, {Name: "Y"}})
	out, err := exec.Command("sh", "-c", "Y=1; "+code+`printf %s "$X"; echo "${Y-unset}"`).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != v+"unset\n" {
		t.Errorf("got %q", out)
	}
}

func TestInitIsValidShell(t *testing.T) {
	for _, sh := range []string{"zsh", "bash"} {
		if _, err := exec.LookPath(sh); err != nil {
			continue
		}
		code, _ := Init(sh)
		if out, err := exec.Command(sh, "-c", code+"type coswitch").CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", sh, err, out)
		}
	}
	if _, err := Init("fish"); err == nil {
		t.Error("fish should be refused")
	}
}

func TestLanesTakenFromAnotherContextSurviveTheTerminalsStateAndShowInThePrompt(t *testing.T) {
	e := env{}
	s := Load(e.getenv)
	// aws came from acme-prod, though its own values equal the context's: only the lane's source is recorded.
	s.Push(Frame{Context: "acme-dev", Lanes: map[string]string{"aws": "acme-prod"}, Guarded: true})
	e.apply(s.Apply(nil, nil, e.lookup))
	if got := e[VarPrompt]; got != "acme-dev*!" {
		t.Errorf("prompt = %q, want acme-dev*!", got)
	}
	back := Load(e.getenv)
	if back.Lanes["aws"] != "acme-prod" || back.Context != "acme-dev" {
		t.Errorf("the state came back as %+v", back.Frame)
	}
	if (Frame{Lanes: map[string]string{"kubectl": "acme-prod"}}).Empty() {
		t.Error("a frame with a lane taken from a context is not empty")
	}
}

// What a terminal remembers reaches the next command: a key shared with another field of the state is lost.
func TestEveryFieldOfAFrameIsKeptBetweenCommands(t *testing.T) {
	s := &State{Frame: Frame{Context: "c", Set: map[string]string{"env.A": "1"}, Lanes: map[string]string{"git": "x"},
		Edited: map[string]string{"variables": "y"}, Over: map[string]bool{"A": true}, Reason: "r", At: 1, Expires: 2, Guarded: true,
		Moved: &Move{From: "/a", To: "/b"}}, Base: map[string]*string{}, By: map[string]string{}}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	got := Load(func(string) string { return base64.RawURLEncoding.EncodeToString(b) })
	if !reflect.DeepEqual(got.Frame, s.Frame) {
		t.Errorf("kept %+v, want %+v", got.Frame, s.Frame)
	}
}
