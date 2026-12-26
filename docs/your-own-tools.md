# Your own tools

If a tool reads a variable, coswitch can switch it.

```sh
coswitch plugin new heroku --sets HEROKU_APP
```

That's all. A context can now say `heroku: client-a-staging`, and `coswitch lane heroku client-a-staging`
switches it alone.

## What it wrote

`~/.config/coswitch/plugins/heroku.yaml`, a file you can edit, share or send us:

```yaml
about: The Heroku app
sets: HEROKU_APP
```

It can say more:

| Key | What it does |
| --- | --- |
| `about` | One line, shown by `coswitch plugin` |
| `sets` | The variable it sets |
| `help` | What to put there, shown while you fill the form |
| `example` | A value, shown the same way |
| `choices` | A command that prints the values to pick from, one a line |
| `check` | A quick command that fails when there is no `$VALUE`, so a switch to something that isn't there says so |
| `missing` | What it says then, such as `heroku has no app $VALUE` |
| `unsets` | Variables the tool listens to first, such as a token. They're put aside while the lane is set |
| `path: true` | The value is a file or folder, so `~` works |

## More than one setting

```yaml
about: The Sentry organisation and project
keys:
  org:
    sets: SENTRY_ORG
  project:
    sets: SENTRY_PROJECT
    choices: "echo web; echo api"
```

```yaml
contexts:
  client-a:
    sentry: {org: client-a, project: web}
```

## When a variable isn't enough

`coswitch plugin new NAME --script` starts a script instead. It is any executable at
`~/.config/coswitch/plugins/NAME`, or named `coswitch-NAME` on your `PATH`. `describe` prints its keys;
`apply` gets its settings as `COSWITCH_<KEY>` and prints `NAME=value` lines.

```sh
#!/bin/sh
case $1 in
  describe) printf 'tenant\tThe tenant the API answers for\n' ;;
  apply)    echo "TENANT_ID=$(lookup-tenant "$COSWITCH_TENANT")" ;;
esac
```

The script can call `coswitch` for what only reads: `coswitch list` anywhere, and `coswitch show` and
`coswitch list --json` in `apply` and `choices`. It can also run a command in another context with
`coswitch run`, as long as that context uses no script of yours. It can't switch the terminal or run a script
plugin again, itself included. coswitch then stops the switch and names your plugin.

## Names, and what goes wrong

- A name you chose for your plugin stays yours when coswitch adds tools or settings.
- A setting that already worked as a built-in in 0.2.1, such as `node: "22"`, keeps its meaning. If you have a
  plugin with the same name, coswitch says which setting it used and where your plugin lives.
  Write `node.workspace: shop` to name your plugin's setting explicitly, or use `coswitch lane plugin:node shop`
  to switch the plugin alone. `coswitch plugin` lists the lane names.
- Sections and context settings already reserved in 0.1.0, such as `venv` and `folder`, remain reserved.
- An older coswitch you keep as `coswitch-old`, or under any other name, is not taken for a plugin. A script that
  calls it is stopped if the two start each other again and again: have it call the coswitch you use now.
  Five `coswitch run` inside one another are stopped too, even if they would have ended by themselves.
- If your machine is still slow after a stop, restart it: a program that was just starting can be left running.
- coswitch can't stop such a script when it starts the older coswitch in the background and ends, when that
  coswitch is a file you may run and not read, or a compressed one, or when coswitch may not see which processes
  run, as in some macOS sandboxes and on systems other than macOS and Linux. It goes on until you end it.
- `coswitch plugin` and `coswitch doctor` say which file isn't read and why. Only the contexts that use it stop.
- If the variable is named like a secret, such as `OPENAI_API_KEY`, coswitch shows `••••••` for the value. It is
  still stored as written, so [keep it in the keychain](secrets.md) instead.
- A script can put a setting in a variable like that too, so `coswitch list --json` and the form mask all of a
  script's settings.

## Share it

If others use the tool too, [send the file](../CONTRIBUTING.md#adding-a-tool) and everyone has the lane in the
next release.
