# Everyday use

## Here

`coswitch` alone opens Here: what this terminal has right now, each lane checked live, and where you can go.

| Key | |
| --- | --- |
| `1`–`5` | one of the contexts shown: all of them when they are few, else those you used last |
| `/` | find any, from a few letters |
| `l` | switch one lane alone |
| `r` | put a changed lane back |
| `s` | save a mix as a new context |
| `+` and `e` | make one, change one |
| `?` | every key |

In the form that `+` and `e` open, type `NAME=value`, press Enter, and type the next one.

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

`COSWITCH_PROMPT` holds the name, with `*` when something changed in this terminal and `!` for a context that
asks before switching. In zsh:

```sh
setopt PROMPT_SUBST
PROMPT='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PROMPT
```

In bash:

```sh
PS1='${COSWITCH_PROMPT:+[$COSWITCH_PROMPT] }'$PS1
```

## Production

```yaml
  client-a-live:
    confirm: true
    expires: 1h
```

`confirm` asks why before the switch, and before taking one of its lanes. `coswitch history` keeps the answers.
`expires` goes back by itself. After the switch your commands just run: the question is asked once, not before
each command.
