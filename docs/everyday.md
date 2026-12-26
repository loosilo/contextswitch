# Everyday use

## Here

`coswitch` alone opens Here: what this terminal has right now, each lane checked live, and where you can go.

| Key | |
| --- | --- |
| `1`–`5` | switch to the context with that number |
| `Tab`, then `a`–`e` | switch to one you used lately that has no number |
| `/` | find any, from a few letters |
| `l` | switch one lane alone |
| `r` | put a changed lane back |
| `s` | save a mix as a new context |
| `+` and `e` | make one, change one |
| `?` | every key |

A number stays with its context. Whatever you switch to, in any terminal, and whatever you add, `1` opens what
it opened yesterday, and the context you are on keeps its number too.

With five contexts or fewer, each has one. With more, the first ones you switch to get the numbers and keep
them, even one you open only once. When several are waiting for a number as Here opens, the most used go first.
`Tab` and `/` reach the rest.

If you remove a context from the file, or rename it there, its number goes to the next context that needs one.
The first time you press it, Here says whose it was and waits for you to press it again.

Numbers are remembered on this machine, for each config file. To have them handed out afresh, delete
`~/.local/state/coswitch/here-numbers`.

In the form that `+` and `e` open, type `NAME=value`, press Enter, and type the next one.

## When a context changes under you

A ✓ means a program started in this terminal gets that value. A context can change after you switched: you
save into it from another terminal, edit it, or store a password again. This terminal keeps what it has, and
Here and `coswitch show` say so:

```text
SLOT   saturday   context now says sunday
DESK   east-wing  ✓

To update: coswitch use hospital
```

A password is never shown: the line reads `keychain now has another`. Nothing switches until you run the
command; only `coswitch set` brings the context's other changes along with yours, and says so. What you
changed in this terminal with `set`, `l` or `take` is still shown as your own change, and the command keeps
it.

## Commands you'll type

```sh
coswitch use client-a          # switch
coswitch show client-a         # see what that would change, first
coswitch run client-a -- npm test
coswitch back
coswitch off
```

`run` gives one command a context and leaves your terminal alone. `coswitch --help` has the rest.

## In your prompt

The installer asks whether to show the context's name before your prompt: `[client-a] ~ %`. If you said no,
or installed before it asked:

```sh
coswitch init --prompt
```

`*` after the name means something changed in this terminal, `!` a context that asks before switching.

A prompt of your own stays as it is, and `coswitch doctor` prints what to add to it: a module for Starship,
a segment for Powerlevel10k or Oh My Posh, or for a `PROMPT` line of yours, this after it in zsh:

```sh
setopt PROMPT_SUBST
PROMPT='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PROMPT
```

and this in bash:

```sh
PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PS1
```

## Production

```yaml
  client-a-live:
    confirm: true
    expires: 1h
```

`confirm` asks why before the switch, and before taking one of the context's lanes. `coswitch back` asks
again when it would bring back the context, a lane taken from it or a production value you switched away
from. An empty answer cancels, and `coswitch off` never asks. `coswitch history` keeps the answers.

`expires` goes back by itself, to what the terminal had before that context. Nobody is there to be asked
then, so if going back would need a reason, coswitch turns off in that terminal and says why. The switch
tells you beforehand which of the two will happen.
