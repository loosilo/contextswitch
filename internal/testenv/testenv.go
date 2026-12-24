// Package testenv keeps a package's tests away from the files of whoever runs them.
package testenv

import (
	"fmt"
	"os"
	"testing"
)

// Run runs the tests with an empty HOME and without the variables that name a person's own files,
// and returns the exit status for TestMain.
func Run(m *testing.M) int {
	home, err := os.MkdirTemp("", "coswitch-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(home)
	for _, name := range []string{
		"XDG_CONFIG_HOME", "XDG_STATE_HOME", "ZDOTDIR", "KUBECONFIG",
		"AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_PROFILE",
		"COSWITCH_CONFIG", "COSWITCH_STATE", "COSWITCH_KEYCHAIN",
	} {
		if err := os.Unsetenv(name); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	if err := os.Setenv("HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}
