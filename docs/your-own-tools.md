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

## Share it

If others use the tool too, [send the file](../CONTRIBUTING.md#adding-a-tool) and everyone has the lane in the
next release.
