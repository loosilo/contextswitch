# Secrets

A context names a secret. The value stays in the macOS Keychain, or the Secret Service on Linux.

```sh
coswitch secret set DB_PASSWORD -c client-a
```

It asks for the value without showing it, and adds this to the context:

```yaml
    secrets:
      DB_PASSWORD: client-a/DB_PASSWORD
```

Switch to `client-a` and `DB_PASSWORD` is there. Leave, and it's gone. Without `-c`, it goes to the context
this terminal is on.

## Use a password inside an address

After storing `DB_PASSWORD`, add this to the same context in `coswitch edit client-a`. In the form that
`coswitch` opens with `e`, you can type it as `DATABASE_URL=postgres://parcels:${DB_PASSWORD}@...`:

```yaml
    env:
      DATABASE_URL: postgres://parcels:${DB_PASSWORD}@db.stg.example/parcels
```

`${secrets.DB_PASSWORD}` also reads the password, and so does `${env.DB_PASSWORD}` where the secret has
taken the place of an inherited variable. The program gets the completed address with
`coswitch use client-a`, `coswitch run client-a -- COMMAND`, or `coswitch take variables client-a`.
Coswitch shows the whole address as `••••••` and keeps only the reference in the contexts file.

The nearest word wins: a plain `DB_PASSWORD` in a context that `extends` another takes the place of the
one the other keeps in the keychain, and the address is built with it.

If a reference or its keychain item is missing, the switch stops. `coswitch show client-a` and
`coswitch doctor` name the setting and what it needs. A keychain variable also takes the place of
a plain variable with the same name inherited from a parent context.

Use keychain references in environment variables or tool settings that pass values in the environment.
Settings that put values in files or command arguments reject keychain references.

## Bring your .env

```sh
coswitch secret import .env.staging -c client-a
coswitch use client-a
```

`client-a` is made if you haven't made it yet. A name that is nearly one you have, such as `clinet-a`, is
asked about first. Without `-c`, import uses the context in this terminal.

The file has one `NAME=value` a line, with or without `export` and quotes. As in the shell, a `#` after a
space starts a comment, so quote a value that holds one.

An address like `https://staging.client-a.example`, a database name, a folder or a sender like
`shop@bakery.example` is written in the context as a plain variable, so you can read it when you switch. A
value that may be a secret goes to the keychain: a password, a token, an address with a password in it, or an
email address under a name such as `SMTP_PASSWORD`. So does a folder or anything else that holds a key: by its
shape, like `sk-live-…`, or by a part that reads as random. Import says which names went where and prints no
values. If a name it wrote in the file does hold a secret, `coswitch secret set NAME -c client-a` moves it to
the keychain.

A line made with a password, like `DATABASE_URL=postgres://app:${DB_PASSWORD}@db.example/app`, is written
in the context with its reference: your program gets the whole address, and the password stays in the
keychain. If neither the file nor the context sets `DB_PASSWORD`, or the context keeps it in the keychain
and it is not there, import gives the command that stores it.
A line with a secret of its own beside the reference goes to the keychain with the `${...}` filled in, and a
later change to what it uses does not reach it. In single quotes, `${...}` is text.

Another line that uses a variable, like `SURVEY_FILE=${SURVEY_DATA}/survey.csv`, is kept as written, so your
program gets the `${SURVEY_DATA}` and not what it stands for. In a folder written in the context you see it as
`$${SURVEY_DATA}`, which is how coswitch writes those two characters. Import names these lines. coswitch can
fill one itself if you write it as `SURVEY_FILE: ${env.SURVEY_DATA}/survey.csv`, or `${HOME}/logs` for
`$HOME/logs`, in `coswitch edit client-a`, outside `secrets`. For one kept in the keychain,
`coswitch secret set NAME -c client-a` gives the whole value.

Import does not read a value that goes over several lines, such as a private key. It says which line that is
and imports nothing. Import a copy of the file without it, then put the key alone in a file of its own:

```sh
coswitch secret set PRIVATE_KEY -c client-a < key.pem
```

Then delete `key.pem` and the copy, if they were made for this: both hold values in plain text.

Import only adds. Run it again after the file changes and it takes the new names. What the context already has
stays as it is, even a password you have since changed. Import names each one where the file says otherwise,
with the command that changes it. In a context that `extends` another, a value that differs from the
inherited one becomes the context's own.

The .env file is not changed: what is written out in it is still plain text. Delete it once nothing else
reads it.

## What is hidden

Values from the keychain and values made with them show as `••••••`. So do variables named like a
secret, such as `API_TOKEN`, and values that refer to them.

In any other value, coswitch hides what signs you in and leaves the rest of the address to read, so you
can share your screen and still see which server you are on:

```
DATABASE_URL  postgres://app:••••••@db.client-a.example/app
REPO          https://••••••@git.example/client/app.git
SIGNED        https://files.example/a.csv?X-Amz-Signature=••••••&x=1
```

It hides:

- the password of an address, also in a list of addresses such as `GOPROXY`
- an access token used to sign in, as in `https://TOKEN@git.example`; a plain user name, as in
  `ssh://git@git.example`, is shown
- signatures, tokens and passwords in the query, such as `X-Amz-Signature`, `sig`, `access_token` and
  `api_key`
- the password in what Bundler takes as `BUNDLE_<HOST>`
- the path of a chat webhook, when the variable's name says it is one, as `SLACK_WEBHOOK_URL` does.
  Under any other name the path is shown, because it looks like any other path

A variable named like a secret that holds an address with a sign-in, such as `PIP_TOKEN_URL`, is shown as
that address with the whole sign-in hidden, user and all: `https://••••••@pypi.example/simple`. It stays
hidden whole when something after the host could be a key: a known token, a UUID, 16 or more letters and
digits together, or a piece of 12 or more characters that isn't words. A shorter key is shown there.

Connection strings that aren't addresses, such as `host=db password=…`, are shown as written.

In a password, write `/`, `?` and `#` percent-encoded (`%2F`, `%3F`, `%23`), as programs expect them.
Written as they are, they can end the address early, and part of the password is then shown.

While you type an address with `://` at a prompt, its password is hidden from the `:` on.

When only a password differs between two values, coswitch says `was the same but for ••••••`. In `--json`
output the dots are inside the string, so a script sees those two values as equal. Only what is printed changes:
programs get the value as it is written, and the config file keeps it. A password in an address you add by
hand is still plain text in that file; `coswitch secret set DATABASE_URL` puts it in the keychain.

[SECURITY.md](../SECURITY.md) lists every file coswitch reads and writes.

On Linux this needs `secret-tool` and a running Secret Service, such as GNOME Keyring or KWallet.
