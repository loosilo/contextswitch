package cli

import (
	"bufio"
	"strings"
	"testing"
	"testing/iotest"
)

// typeByHand gives the prompt one byte at a time, so it draws after each key, and returns every frame.
func typeByHand(t *testing.T, question, typed string) []string {
	t.Helper()
	var out strings.Builder
	p := newPrompt{bufio.NewReader(iotest.OneByteReader(strings.NewReader(typed + "\r"))), &out, 100}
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
		p := newPrompt{bufio.NewReader(strings.NewReader(typed + "\r")), &strings.Builder{}, 100}
		if got, err := p.line("Name: ", false); err != nil || got != want {
			t.Errorf("typed %q: got %q, %v", typed, got, err)
		}
	}
	p := newPrompt{bufio.NewReader(strings.NewReader("ab\x1b\x03")), &strings.Builder{}, 100}
	if _, err := p.line("Name: ", false); err == nil {
		t.Error("ctrl-c after Escape did not leave")
	}
}

// Lines pasted together are all variables: none is the answer to a question asked on the way, and a blank
// one between them does not end the list.
func TestNewKeepsEveryPastedLine(t *testing.T) {
	a, _, _ := importFixture(t, "contexts: {}\n", "", memorySecrets{})
	var out strings.Builder
	p := newPrompt{bufio.NewReader(strings.NewReader("API_TOKEN=zqvbnm1\rDB_PASSWORD=zqvbnm2\r\rAPP_MODE=test\r\r")), &out, 100}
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
	p := newPrompt{bufio.NewReader(strings.NewReader("DB_PASSWORD=zqvbnm2\ry\r")), &out, 100}
	if yes, err := p.yes("Keep API_TOKEN in your keychain?"); err != nil || !yes {
		t.Fatal(yes, err)
	}
	if said := out.String(); strings.Contains(said, "zqvbnm") || !strings.Contains(said, "Answer y or n first") {
		t.Errorf("said %q", said)
	}
}
