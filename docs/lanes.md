# Change one thing for now

You're working for the bakery, and nearly everything in this terminal is right: the database, the email on your
commits, the versions. Only this once, you want its API to be the one running on your own machine.

contextswitch is what got you there. It keeps what each piece of work needs under a name, and
`coswitch use bakery` gives all of it to one terminal ([your first switch](start.md) takes a few commands). This
page is for changing one thing of it, in this terminal, and putting it back.

## Change a value

<!-- run -->
<!-- ignore: since \d\d:\d\d -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch && awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/lanes.md" > ~/.config/coswitch/config.yaml
-->
```console
$ coswitch use bakery
Switched to bakery
  API_HOST   bakery.test
  git        ada@bakery.example
  terraform  staging
$ coswitch set API_HOST=localhost:4000
Set API_HOST to localhost:4000 in this terminal only (was bakery.test).
  ~ API_HOST=localhost:4000 (was bakery.test)   API_HOST
bakery is unchanged in ~/.config/coswitch/config.yaml. Undo: coswitch back. Keep: coswitch save
```

That holds in this terminal, until you undo it or close the window. The saved `bakery` is as it was, and so is
every other terminal. `show` keeps track for you:

<!-- continue -->
<!-- ignore: since \d\d:\d\d -->
```console
$ coswitch show
Contexts read from ~/.config/coswitch/config.yaml
This terminal: bakery with changes, since 06:05
  API_HOST               localhost:4000   changed here, saved: bakery.test
  git.email              ada@bakery.example
  terraform              staging
  lanes: variables by hand; git and terraform from bakery
```

The last line says where each part comes from. coswitch calls such a part a **lane**: your variables are one,
your git identity is one, and each tool is one.

`coswitch back` undoes the change:

<!-- continue -->
```console
$ coswitch back
Back to bakery (was bakery with changes).
  API_HOST   bakery.test  was localhost:4000
  git        ada@bakery.example
  terraform  staging
```

## Take a part from another name

Here are the two names these examples use, as `coswitch edit` shows them. Such a name, with the
settings under it, is called a **context**:

```yaml
contexts:
  bakery:
    API_HOST: bakery.test
    git: ada@bakery.example
    terraform: staging

  museum:
    API_HOST: museum.test
    git: ada@museum.example
```

You want the museum's server to compare with, and to stay who you are:

<!-- continue -->
```console
$ coswitch take variables museum
Took variables from museum, in this terminal only.
  ~ API_HOST=museum.test (was bakery.test)   API_HOST
bakery's other lanes and ~/.config/coswitch/config.yaml are unchanged. Undo:
coswitch back
$ git var GIT_AUTHOR_IDENT
Ada <ada@bakery.example> 1798347909 +0100
```

The API is the museum's now. Your commits still go out as the bakery's.

`variables` is the part with all of a context's variables and passwords together. The others are called by the
tool's name, such as `git` or `terraform`, and `coswitch plugin` lists them.

## Point one tool somewhere else

<!-- continue -->
```console
$ coswitch lane terraform sandbox
Switched terraform alone, in this terminal only.
  staging → sandbox
  ~ TF_WORKSPACE=sandbox (was staging)   terraform
bakery's other lanes and ~/.config/coswitch/config.yaml are unchanged. Undo:
coswitch back
$ terraform workspace show
sandbox
```

Terraform itself says so.

<a id="keep-it-or-dont"></a>

## Keep it, or drop it

A mix that turned out useful can have a name of its own:

<!-- continue -->
```console
$ coswitch save bakery-compare --yes
Created context bakery-compare in ~/.config/coswitch/config.yaml:
  extends: bakery
  API_HOST: museum.test
  terraform: sandbox
```

It holds only what differs from `bakery` and takes the rest from there. Without a name, `coswitch save` changes
the context you're on.

To drop one change and keep the others, name the part: `coswitch reset terraform`. `coswitch reset` alone puts
all of them back.

<a id="switch-one-alone"></a>

## Which word was it again?

| You want | Type |
| --- | --- |
| one value changed | `coswitch set API_HOST=localhost:4000` |
| what another context has | `coswitch take variables museum` |
| a tool on something you name | `coswitch lane terraform sandbox` |
| that tool as the context has it | `coswitch reset terraform` |
| the last change undone | `coswitch back` |
| all of it gone, the context too | `coswitch off` |
| this mix under a name | `coswitch save bakery-compare` |

Or type `coswitch` alone, which opens a screen, and press `l`: there you pick from a list.

## Finer points

- **`lane` replaces, `set` adjusts.** `coswitch lane git bob@bakery.example` makes that email all there is, so a
  name and an SSH key the context had are gone from this terminal, and it says so.
  `coswitch set git.email=bob@bakery.example` changes the email and leaves them.
- **What you type wins over the keychain.** `coswitch set DB_PASS=mine` gives this terminal `mine` and leaves
  the stored password alone. It isn't written to a file. To keep it, use
  `coswitch secret set DB_PASS -c bakery`.
- **A tool pointed at production asks why first,** whether you type it with `lane`, `set`, `use` or `run`.
  [Be asked before production](production.md) says what counts, and what doesn't ask.
- **A context can be marked so that it [asks for a reason](production.md) before you go there.** What you take
  from it goes on asking when you change it, until you put it back, and `coswitch back` asks before it returns
  to it.
- **A value can be made from others,** such as `LOG: ~/logs/${context}.log`. When you take one, `${context}` is
  the name it came from, and [any other `${...}`](contexts.md#a-value-made-from-another) is filled in from this
  terminal.

## Next

If you change the same things every time, they want a name of their own: [Go from local to staging and
live](environments.md). The tools that can be switched this way are on [Switch Node, Docker, Terraform and
more](tools.md).
