# Get passwords out of your files

You have a `.env` in every project, with passwords in it, in folders you might zip, share or commit.
contextswitch can take one in with a single command: the passwords go to your system's keychain, the rest to a
settings file you can read, and all of it under a name you choose. Type that name in a terminal, and programs
you start there get every value. Your other terminals get nothing, and when you switch to another name, this one
loses them again.

```sh
coswitch secret import .env -c bakery
coswitch use bakery
```

`coswitch` is the command. If you don't have it, [installing it](start.md) comes first. To see what those two
lines do, take this file:

```text
DB_HOST=db.bakery.test
DB_PASS=plum-tart
DB_URL=postgres://app:${DB_PASS}@db.bakery.test
```

<a id="bring-your-env"></a>

## Bring the file in

<!-- run: needs a keychain -->
<!-- setup
eval "$(coswitch init bash)"
awk '/^```text/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/secrets.md" > .env
-->
```console
$ coswitch secret import .env -c bakery
Created context bakery in ~/.config/coswitch/config.yaml.
Written in ~/.config/coswitch/config.yaml:
  DB_HOST, DB_URL
Hidden in the macOS Keychain:
  DB_PASS
Switch to it with `coswitch use bakery`.
What is written out in .env is still plain text; delete it once nothing else
reads it.
```

`-c bakery` is the name it goes under. Such a name, with the settings under it, is called a **context**, and
this one is made if you have none of that name. Leave `-c` out, and the values go to the context this terminal
is on.

The file has one `NAME=value` on each line. A line may begin with `export`, and a value may be in quotes.

Then switch:

<!-- continue: needs a keychain -->
```console
$ coswitch use bakery
Switched to bakery
  DB_HOST    db.bakery.test
  DB_PASS    ••••••  new
  DB_URL     postgres://app:••••••@db.bakery.test  new
$ echo $DB_URL
postgres://app:plum-tart@db.bakery.test
```

On your screen the password is dots and the rest of the address can be read, so you see which database this
terminal is on. Beside a value with dots in it, `new` means the terminal didn't have that variable, `changed` that
it had another value, and `same` that nothing moved. Your program gets the real address, password included.
Start it the way you always do, from this terminal. One that was already running keeps what it was started
with.

## If your app reads .env itself

Many do. So which value does it get, the one in the terminal or the one in the file? That depends on how it
reads the file:

| How the file is read | Who wins |
| --- | --- |
| dotenv in Node or Python, as it comes | the terminal |
| `node --env-file=.env` | the terminal |
| dotenv with `override` on | the file |
| Python's `dotenv run` | the file, unless you add `--no-override` |
| `source .env` in a shell script | the file |

Where the terminal wins, your app follows the switch even while the file is there. Where the file wins, the app
goes on using it, whatever you switched to. Change that setting, or take the file away.

## Then delete the file

The import doesn't change your `.env`, so the passwords are still in it. Move it out of the folder and start
your program once more. If it runs, delete the file. It may be the only other copy of those passwords, so do try
first.

## Add or change one

```console
$ coswitch secret set MAIL_PASS -c bakery
Value for MAIL_PASS in bakery (not shown):
Stored bakery/MAIL_PASS in the macOS Keychain.
```

It asks for the value and doesn't show what you type. The same command changes one. A terminal that's already on
the bakery gets it with the next `coswitch use bakery`.

`coswitch secret ls` lists what you have. `coswitch secret rm MAIL_PASS -c bakery` deletes one, from the context
and from the keychain.

## Where they are kept

On a Mac, in the macOS Keychain. On Linux, in your desktop's keyring, which is GNOME Keyring or
KWallet. coswitch reaches it with `secret-tool`, from the package `libsecret-tools` on Debian and Ubuntu. A server
usually has no keyring. Everything but passwords works there, and a password can come [from a file only you can
read](scripts.md#a-server-without-a-keyring).

Your contexts file, `~/.config/coswitch/config.yaml`, only says where to look:

```yaml
contexts:
  bakery:
    DB_HOST: db.bakery.test
    secrets:
      DB_PASS: bakery/DB_PASS
```

`bakery/DB_PASS` is what the password is called in the keychain: the context, then the variable.
[SECURITY.md](../SECURITY.md) lists every file coswitch reads and writes.

<a id="use-a-password-inside-an-address"></a>

## A password inside an address

An address like `DB_URL` stays readable in the file, with `${DB_PASS}` where the password goes, and coswitch
fills it in when you switch. You can write such a line yourself, with `coswitch edit bakery`, once the password
is stored. (Or type `coswitch`, press `e`, and enter it in the form as `NAME=value`.)

```yaml
contexts:
  bakery:
    secrets:
      DB_PASS: bakery/DB_PASS
    DB_URL: postgres://app:${DB_PASS}@db.bakery.test
```

If the password isn't in the keychain, the switch stops, names what is missing and prints the command that
stores it. `coswitch show bakery` and `coswitch doctor` tell you the same without a switch. [Running one command](scripts.md) in the context, or [borrowing its
variables](lanes.md), fills in the address the same way. Your program never starts with half an address. Without
`${DB_PASS}`, a password you type straight into `DB_URL` stays in the file as plain text.
`coswitch secret set DB_URL -c bakery` moves the whole address to the keychain.

<a id="what-is-hidden"></a>

## What shows as dots

Values from the keychain, variables that are named like a secret, such as `API_TOKEN`, and values made with
either.

An address made with a secret is the exception. Write `${DB_PASS}` where the password goes, and only that part
is dots:

```text
DB_URL
  postgres://app:••••••@db.bakery.test
```

The same goes for a secret that is the user, a whole part of the path, or a value after the `?`. All of an
address is dots when

- its variable is named like a secret itself,
- the whole of it is in the keychain,
- it doesn't begin like `postgres://` or `https://`, or has a space or a `|` in it,
- the secret is stuck to other text, as in `/shop-${DB_PASS}`,
- it has two `@`, or a `/`, `?` or `#` before the `@`, since a password can hold those signs,
- something that looks like a key is written in it as it is,
- or coswitch can't be sure which part was the secret, as after you change a line while a terminal still has
  its old value.

A value you had set before your first switch can be read this way only when your context keeps its own secret
where a password or a `token=` goes. A secret kept in the path, for one, means the old value is all dots.

In any other value, coswitch hides what signs you in and leaves the rest of the address to read. So you can
share your screen and still see which server you're on:

```text
DATABASE_URL
  postgres://app:••••••@db.test/app
REPO
  https://••••••@git.test/app.git
```

Everything else is shown as it is. Only what is printed changes: your program gets the whole value, and the file
keeps it as you wrote it. What you print yourself, with `echo $DB_URL` say, isn't hidden. [The
details](#which-part-of-an-address-is-hidden) are further down.

## When the import surprised you

**A password ended up readable in the contexts file.** `coswitch secret set NAME -c bakery` moves it to the
keychain. The import goes by the name and by how the value looks: passwords, tokens, an address with a password
in it, anything that holds a key, such as `sk-live-…`. A server's address, a folder or an email stays readable,
unless its name says password, as `SMTP_PASSWORD` does. The import can miss a plain word. It says which names
went where and never prints a value.

**It names a password that is missing.** A line uses `${DB_PASS}`, and neither the file nor the keychain has it.
The import prints the command that stores it.

**You imported again and the old value is still there.** Import only adds. It takes new names, and for each
value that differs it prints the command that changes it.

**It asked about the name.** You typed one that is nearly a name you have, such as `bakrey`. It asks before it
makes a new one.

**It says a value goes over several lines, and imports nothing.** That is usually a private key, and it names
the line. Import a copy of the file without it, and store the key from a file of its own:
`coswitch secret set PRIVATE_KEY -c bakery < key.pem`. Then delete `key.pem` and the copy.

**A `#` cut a value short.** After a space it starts a comment, as in the shell. Put the value in quotes.

**Your program gets the letters `${DATA}` and not the folder.** Your `.env` had a line like
`LOGS=/var/${DATA}/logs`. The import fills in passwords only, so it kept this line as text and named it. Open
`coswitch edit bakery` and change `$${DATA}` to `${env.DATA}` in it, and coswitch fills it in. For `$HOME/logs`
write `${HOME}/logs`. If the import put that line in the keychain, as it does with `LOGS=${DATA}/logs`, store
the whole value instead, with `coswitch secret set LOGS -c bakery`.

**You changed a password and an address still has the old one.** That address held a second secret, written out,
so the import put all of it in the keychain with the old password in it. Store the whole address again:
`coswitch secret set DB_URL -c bakery`.

**A `${...}` was taken as text.** It stood in single quotes, where the shell takes it as text too.

## Which part of an address is hidden

- **The password** of an address, also in a list of addresses such as `GOPROXY`, and the one Bundler reads from
  `BUNDLE_<HOST>`.
- **A token before the `@`,** as in `https://TOKEN@git.example`. What could be a plain user
  name, as in `ssh://git@git.example`, is shown.
- **Signatures, tokens and passwords after the `?`,** such as `X-Amz-Signature`, `sig`, `access_token` and
  `api_key`.
- **The path of a chat webhook,** when the variable's name says it is one, as `SLACK_WEBHOOK_URL` does. Under
  any other name it looks like any other path, and is shown.

When the variable is named like a secret, as `PIP_TOKEN_URL` is, all of the address is dots.

Three things to know:

- **A `/`, `?` or `#` in a password** has to be written `%2F`, `%3F` or `%23`, as programs expect. Written as it
  is, it can end the address early, and part or all of the password is shown.
- **A line that isn't an address,** such as `host=db password=…`, is shown as written.
- **When only the password changed,** coswitch says `was the same but for ••••••`. With `--json` the old and the
  new value read alike, so a script sees no difference.

While you type an address with `://` at a prompt, its password is hidden from the `:` on. If it begins with a
digit, it shows for as long as it could still be a port.

## Rarely needed

- `${secrets.DB_PASS}` means the password and nothing else. `${DB_PASS}` means the context's password, or else
  the variable your terminal had before coswitch. `${env.DB_PASS}` means the context's own
  `DB_PASS` too, plain or from the keychain, but never the terminal's: if the context has none, the switch stops.
- A context can [build on another](environments.md). When both have a `DB_PASS`, the one you switch to wins,
  also inside an address that only the other one has.
- If you import into such a context, it gets the values that differ from the one it builds on.
- `${DB_PASS}` works in variables, and in a tool's setting that becomes a variable. A setting that would end up
  in a file or in a command's arguments refuses it.

## Next

The bakery's test system has its password. The live one has another: [Go from local to staging and
live](environments.md).
