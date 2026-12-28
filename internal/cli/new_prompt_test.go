package cli

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/loosilo/contextswitch/internal/hold"
)

// typeByHand gives the prompt one byte at a time, so it draws after each key, and returns every frame.
func typeByHand(t *testing.T, question, typed string) []string {
	t.Helper()
	var out strings.Builder
	p := &newPrompt{in: bufio.NewReader(iotest.OneByteReader(strings.NewReader(typed + "\r"))), out: &out, width: 100}
	if got, err := p.line(question, true); err != nil || got != typed {
		t.Fatalf("read %q: got %q, %v", typed, got, err)
	}
	return strings.Split(out.String(), "\r\x1b[2K")
}

// A token typed into an address by hand is not yet told from a host: none of it may show, not even before
// the @ that says what it was.
func TestNewDrawsNothingOfATokenTypedBeforeItsAt(t *testing.T) {
	const address = "https://ghp_aB3x9QmZ7rT2vK8nLp4sW6yD1fG5hJ0cE3uX@host.example"
	for _, c := range []struct{ question, typed string }{
		{"  ", "SITE=" + address},
		{"SITE=", address},
		{"  ", address},
		{"  ", `SITE="` + address + `"`},
	} {
		for _, frame := range typeByHand(t, c.question, c.typed) {
			if strings.Contains(frame, "://g") || strings.Contains(frame, `://"g`) {
				t.Errorf("%q typed %q drew %q", c.question, c.typed, frame)
				break
			}
		}
	}
}

func TestNewShowsAnOrdinaryAddressByEnter(t *testing.T) {
	for _, typed := range []string{"SITE=https://db.example", "SITE=https://db.example:8443", "SITE=https://db.example/app"} {
		frames := typeByHand(t, "  ", typed)
		if got := frames[len(frames)-1]; got != "  "+typed+"\r\n" {
			t.Errorf("typed %q, left on screen %q", typed, got)
		}
	}
}

func TestNewDrawsNoPasswordTypedWithoutAnEquals(t *testing.T) {
	for _, frame := range typeByHand(t, "  ", "password zqvbnmwe") {
		if strings.Contains(frame, "zq") {
			t.Fatalf("drew %q", frame)
		}
	}
}

// Option with an arrow or with Backspace sends Escape and a key: losing every answer for it helps nobody.
func TestNewKeepsWhatIsTypedThroughEditingKeys(t *testing.T) {
	for typed, want := range map[string]string{
		"ab\x1b\x7fc": "abc", "ab\x1bbc": "abc", "ab\x1b[Dc": "abc", "ab\x1bOHc": "abc", "ab\x1b": "ab",
	} {
		p := &newPrompt{in: bufio.NewReader(strings.NewReader(typed + "\r")), out: &strings.Builder{}, width: 100}
		if got, err := p.line("Name: ", false); err != nil || got != want {
			t.Errorf("typed %q: got %q, %v", typed, got, err)
		}
	}
	p := &newPrompt{in: bufio.NewReader(strings.NewReader("ab\x1b\x03")), out: &strings.Builder{}, width: 100}
	if _, err := p.line("Name: ", false); err == nil {
		t.Error("ctrl-c after Escape did not leave")
	}
}

// Lines pasted together are all variables: none is the answer to a question asked on the way, and a blank
// one between them does not end the list.
func TestNewKeepsEveryPastedLine(t *testing.T) {
	a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
	var out strings.Builder
	// The list ends with an Enter of the person's own, which arrives after the paste.
	paste := strings.NewReader("API_TOKEN=zqvbnm1\rDB_PASSWORD=zqvbnm2\r\rAPP_MODE=test\r\r")
	p := &newPrompt{in: bufio.NewReader(io.MultiReader(paste, strings.NewReader("\r"))), out: &out, width: 100}
	d := newDraft{name: "bakery", folder: "~/bakery"}
	if err := a.newVariables(p, &d, t.TempDir()); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if len(d.typed) != 3 || !d.typed["API_TOKEN"].secret || d.typed["APP_MODE"].value != "test" {
		t.Errorf("kept %v", d.typed)
	}
	if strings.Contains(out.String(), "zqvbnm") {
		t.Errorf("drew %q", out.String())
	}
}

// A paste that arrives in pieces can still reach a question: it is not drawn there, and not dropped in silence.
func TestNewSaysWhenAVariableAnswersAQuestion(t *testing.T) {
	var out strings.Builder
	p := &newPrompt{in: bufio.NewReader(strings.NewReader("DB_PASSWORD=zqvbnm2\ry\r")), out: &out, width: 100}
	if yes, err := p.yes("Keep API_TOKEN in your keychain?"); err != nil || !yes {
		t.Fatal(yes, err)
	}
	if said := out.String(); strings.Contains(said, "zqvbnm") || !strings.Contains(said, "Answer y or n first") {
		t.Errorf("said %q", said)
	}
}

// chunks is a terminal: each chunk is what one read of it finds waiting.
func chunks(out io.Writer, each ...string) *newPrompt {
	readers := make([]io.Reader, len(each))
	for i, chunk := range each {
		readers[i] = strings.NewReader(chunk)
	}
	return &newPrompt{in: bufio.NewReader(io.MultiReader(readers...)), out: out, width: 100}
}

func TestNewEndsAndSavesOnlyOnAnEnterOfItsOwn(t *testing.T) {
	const start, end = "\x1b[200~", "\x1b[201~"
	for name, each := range map[string][]string{
		"one assignment and two blank lines":   {"APP_MODE=test\r\r\r"},
		"blank lines alone":                    {"APP_MODE=test\r", "\r\r\r"},
		"marked as a paste":                    {start + "APP_MODE=test\r\r\r" + end},
		"marked, and read line by line":        {start + "APP_MODE=test\r", "\r", "\r", "\r" + end},
		"marked, its end read on its own":      {start + "APP_MODE=test\r\r\r", end},
		"marked and pasted at the summary too": {start + "APP_MODE=test\r" + end, "\r", start + "\r\r" + end},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
			var out strings.Builder
			// Nobody presses Enter after the paste: at its end the terminal closes, and nothing is saved.
			p := chunks(&out, append([]string{"\r"}, each...)...)
			_, err := a.newQuestions(t.TempDir(), newGitFacts{}, p)
			var code exitError
			if !errors.As(err, &code) {
				t.Errorf("the paste answered every question: %v\n%s", err, out.String())
			}
		})
	}
}

func TestNewTakesAPasteThenEnterByHand(t *testing.T) {
	const start, end = "\x1b[200~", "\x1b[201~"
	for name, each := range map[string][]string{
		"as it is":            {"APP_MODE=test\r\r\r", "\r", "\r"},
		"marked":              {start + "APP_MODE=test\r\r\r" + end, "\r", "\r"},
		"marked, no line end": {start + "APP_MODE=test" + end, "\r", "\r", "\r"},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
			var out strings.Builder
			p := chunks(&out, append([]string{"\r"}, each...)...)
			draft, err := a.newQuestions(t.TempDir(), newGitFacts{}, p)
			if err != nil || draft.typed["APP_MODE"].value != "test" || len(draft.typed) != 1 {
				t.Errorf("got %v, %v\n%s", draft.typed, err, out.String())
			}
		})
	}
}

// A token in a folder added to PATH is neither drawn as it is typed nor shown before saving.
func TestNewNeverDrawsATokenInPATH(t *testing.T) {
	const token = "ghp_16C7e42F292c6912E7710c838347Ae178B4a"
	for _, typed := range [][]string{
		{"PATH=$PATH:/opt/" + token + "/bin\r"},
		{"PATH=$PATH:" + token + "\r"},
		{"PATH\r", "$PATH:$HOME/tools/" + token + "\r"},
		{"PATH=/opt/kJ8sQ2mN7xR4vL9pT3wZ6bY1/bin:$PATH\r"},
	} {
		a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
		var out strings.Builder
		// One key at a time, as typed: every step of it is drawn.
		keys := []string{"\r"}
		for _, line := range typed {
			keys = append(keys, strings.Split(line, "")...)
		}
		keys = append(keys, "\r", "n", "\r")
		_, err := a.newQuestions(t.TempDir(), newGitFacts{}, chunks(&out, keys...))
		if said := out.String(); strings.Contains(said, "16C7") || strings.Contains(said, "kJ8sQ2mN") || !strings.Contains(said, "Save and switch") {
			t.Errorf("%q: %v\n%q", typed, err, said)
		}
	}
}

// Folders people have are drawn as they are.
func TestNewDrawsOrdinaryFoldersInPATH(t *testing.T) {
	for _, folders := range []string{
		"$PATH:$HOME/.npm-global/bin", "/opt/homebrew/opt/python@3.12/libexec/bin:$PATH", "$PATH:./node_modules/.bin",
		"/Applications/Visual Studio Code.app/Contents/Resources/app/bin:$PATH", "$PATH:/usr/local/texlive/2024basic/bin",
		"$PATH:$HOME/sk-SK/ghc-9.4/bin",
	} {
		var out strings.Builder
		p := chunks(&out, append(strings.Split("PATH="+folders, ""), "\r")...)
		if _, err := p.line("  ", true); err != nil || strings.Contains(out.String(), "•") {
			t.Errorf("%q: %v\n%q", folders, err, out.String())
		}
	}
}

// Git takes its own address for an empty one, so a number that stood for none would change nothing.
func TestNewOffersNoEmptyAddressToChoose(t *testing.T) {
	var out strings.Builder
	p := &newPrompt{in: bufio.NewReader(strings.NewReader("2\r")), out: &out, width: 100}
	got, err := askNewGit(p, newGitFacts{inside: true, now: "nia@bakery.example", choices: []hold.Choice{
		{Address: "nia@bakery.example", Why: "2 commits here"},
		{Address: "", Why: "1 commit here"},
		{Address: "nia@elsewhere.example", Why: "1 commit here"},
	}})
	if err != nil || got != "nia@elsewhere.example" {
		t.Errorf("2 chose %q, %v\n%s", got, err, out.String())
	}
	if !strings.Contains(out.String(), "(no address)") {
		t.Errorf("the commits with no address are not shown:\n%s", out.String())
	}
}
