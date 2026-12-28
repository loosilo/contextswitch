# End-to-end tests

Each `.txtar` file is a [testscript](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript): commands,
then the files they use. Run one with `go test ./e2e -run TestScripts/switch`. A script starts in an empty
`$WORK` with the `home/` that `e2e/sandbox.sh` makes (an AWS SSO session and a `local` profile, a
`rancher-desktop` kube context, two pyenv Pythons, a throwaway keychain), and most bring their own
`home/.config/coswitch/config.yaml`.

On top of testscript's commands:

```
terminal zsh|bash FILE      run FILE in a new terminal of that shell, with coswitch's shell function
terminal -tty zsh FILE [SHOWN TYPED]...
                            the same in a 110-column pseudo-terminal, so coswitch asks its questions;
                            each time the terminal shows SHOWN, type TYPED and Enter;
                            {up} {down} {right} {left} {esc} {enter} in TYPED are those keys;
                            a TYPED that starts with = is sent as it is, with no Enter (for a screen that
                            stays open, where a key is a command);
                            {close} as the last answer closes the terminal instead of sending a key
[floci] [kubectl] [keychain]
                            Floci is running; the sandbox has kubectl; secrets have a keychain
[v0.2.1]                    the released 0.2.1 is at $WORLD/coswitch-0.2.1, built from its tag, and at
                            $WORLD/coswitch-unknown in a build that cannot be told from a plugin
```

`terminal` puts all that the terminal printed in `stdout`, with the shell's process ID (which names its
kubeconfig) shown as `$$`. It fails when FILE does, or after `$TERMINAL_TIMEOUT` (30s). To check a command that
should fail, print its status (`coswitch use nope; echo "exit $?"`): `! terminal` would pass a hung script too.

Ordinary Linux test runs skip secrets and do not inherit the desktop session bus. To test secrets, install
`zsh`, `dbus-x11`, `gnome-keyring`, and `libsecret-tools`, then run:

```sh
dbus-run-session -- bash e2e/secret-service.sh
```

This runs `secrets.txtar` against an isolated GNOME keyring. It prints the process owning Secret Service
and fails if the session or secret-tool is missing. The script checks storing, switching, masking, and
deleting a secret; it needs neither AWS nor kubectl.
