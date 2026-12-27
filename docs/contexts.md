# Contexts

A context is a name for everything a piece of work needs. They live in one file,
`~/.config/coswitch/config.yaml`. `coswitch edit` opens it, and won't save an edit that doesn't parse.

```yaml
contexts:
  client-a:
    description: the shop we run for client A
    folder: ~/work/client-a
    API_URL: https://staging.client-a.test
    secrets: {DB_PASSWORD: client-a/DB_PASSWORD}
    git: ada@client-a.example
    node: "22"
    terraform: staging

  client-a-live:
    extends: client-a
    API_URL: https://api.client-a.test
    terraform: live
    confirm: true
    expires: 1h
```

Anything in capitals is a variable. You can group them under `variables:`. Other settings belong to a
[lane](lanes.md).

To make a context by hand, run `coswitch` and press `+`. If you already have a .env file, use
[`coswitch secret import .env -c client-a`](secrets.md#bring-your-env).

**A context touches only what it names.** If it says nothing about Docker, Docker stays as it was.

## Building on another

`extends` starts from another context and changes what differs. To leave something out that the parent has,
say `null`:

```yaml
  client-a-offline:
    extends: client-a
    API_URL: null
    git: null
```

On a lane, `null` leaves out all the parent says about it. `git: {ssh_key: null}` leaves out one key.

`coswitch diff client-a client-a-live` shows what differs between any two.

## One value or several

Most lanes need one value, and one line: `docker: colima`. When a lane has more, open it up:

```yaml
    git:
      name: Ada Lovelace
      email: ada@client-a.example
      ssh_key: ~/.ssh/client-a
```

With an `ssh_key`, git signs in with that key and no other, whatever keys your `~/.ssh/config` names. The rest
of that file still holds, and the file itself isn't touched. A machine it jumps through is still signed in to
with the key you have for it. Some `Include` lines only ssh can work out, such as one with `${...}` or `%` in
its path, or `[^x]` in its pattern. Those are left as written, so keys named in the files they read are still
offered, and the switch names the line. `git config user.email` goes on showing what is in your files, because
the switch is in the terminal. `git var GIT_AUTHOR_IDENT` shows who a commit will be from.

`coswitch set` with nothing after it lists every key there is.

## Paths in variables

Write `SURVEY_DATA: ~/data/estuary` and your program gets the full path under your home directory.
A value of just `~` gives your home directory, and a value that refers to such a variable, like
`sqlite:///${env.SURVEY_DATA}/survey.db`, gets the full path too. This works when you switch, run a command
in the context, or take its variables. `~someone`, a tilde you write later in a value, and values from the
keychain stay as written.

## Values from other values

`${...}` refers to another setting and `${context}` to the context's name. A name in capitals reads
a [secret of the context](secrets.md#use-a-password-inside-an-address) if the context has one with that name,
or a variable from before coswitch switched this terminal:

```yaml
    LOG_FILE: ${HOME}/logs/${context}.log
    APP_NAMESPACE: ${kubernetes.namespace}
```

An unset reference stops the switch and names the setting that uses it. Write `$${` for a literal `${`.

## What a context does when you switch

| Key | What happens |
| --- | --- |
| `description` | Shown beside the name |
| `folder` | `use` takes you there. `back` and `off` return you, unless you have since moved elsewhere |
| `confirm: true` | Asks why before you switch to it, take a lane of it or go `back` to it, and keeps the answer in `coswitch history` |
| `expires: 1h` | Goes back at the first prompt after that time, without moving you. If going back would need a reason, coswitch turns off |

Changing folder never switches anything.
