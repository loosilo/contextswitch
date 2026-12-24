package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBashSourceCheckIgnoresNonSourcingText(t *testing.T) {
	for _, text := range []string{
		`# source ~/.bashrc`,
		`echo 'source ~/.bashrc'`,
		`later() { source ~/.bashrc; }`,
		`( source ~/.bashrc )`,
		`source ~/.bashrc &`,
	} {
		t.Run(text, func(t *testing.T) {
			home := t.TempDir()
			if err := os.WriteFile(filepath.Join(home, ".bash_profile"), []byte(text+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if (&app{home: home}).bashSourcesRC() {
				t.Fatal("non-sourcing text suppressed the warning")
			}
		})
	}
}
