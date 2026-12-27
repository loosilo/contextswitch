# Be asked before production

You meant staging. contextswitch gives each system you work on a name, and `coswitch use shop-live` moves one
terminal to it: the addresses, the passwords, the Terraform workspace. Your other terminals stay where they are.
Mark the live one, and it asks you why before it goes there:

```text
$ coswitch use shop-live
shop-live asks why before switching (confirm: true).
Your reason is kept in `coswitch history`.
Reason (empty to cancel):
```

Press Enter on an empty line and nothing has happened. Type a reason, and this terminal is on live, for an hour
if you like, and then goes back by itself.

If you don't have it yet, [make a first switch](start.md), then come back for this.

## Mark the live one

`coswitch edit` opens the file with your names. Each, with the settings under it, is called a **context**:

```yaml
contexts:
  shop-staging:
    API_HOST: staging.shop.test
    terraform: staging

  shop-live:
    API_HOST: api.shop.test
    terraform: live
    confirm: true
    expires: 1h
```

`confirm: true` asks. `expires: 1h` is the hour; `10m` and `8h` work too. Each can have its own
[password](secrets.md#add-or-change-one), kept in your system's keychain and not in this file.

You can give the reason straight away:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch && awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/production.md" > ~/.config/coswitch/config.yaml
coswitch use shop-staging
-->
```console
$ coswitch use shop-live --reason "refund 1042"
Switched to shop-live  production
  API_HOST   api.shop.test  was staging.shop.test
  terraform  live  was staging
shop-live expires in 1h; this terminal then goes back to shop-staging.
```

`production` in the first line reminds you that this name has `confirm: true`.

## It goes back by itself

Each time your prompt appears, coswitch looks at the clock, and after the hour it takes this terminal back to
staging.

**The first command you type in a terminal you left still goes to live.** Its prompt was there before the hour
was up. So press Enter on an empty line first, and it says `shop-live expired; back to shop-staging.` It leaves
you in the folder you're in.

You don't have to wait for it:

<!-- continue -->
```console
$ coswitch back
Back to shop-staging (was shop-live).
  API_HOST   staging.shop.test  was api.shop.test
  terraform  staging  was live
```

If the place you came from asks for a reason too, coswitch doesn't go there by itself, since nobody may be there
to answer. Then this terminal gets back what it had before you first switched, and coswitch says why. When
you switch to live, it already tells you where the hour will end.

## When you were on live, and why

<!-- continue -->
```console
$ coswitch history
Dec 27 06:05  use  shop-staging
Dec 27 06:05  use  shop-live  reason: refund 1042
```

This is kept on your machine, for you.

## What it guards, and what it doesn't

It asks at the switch. After that, every command in this terminal goes to live without another question. And a
command that names its own target, such as `ssh api.shop.test`, goes there whatever this terminal is on.

It also asks when you:

- run one command there, with `coswitch run shop-live`
- return to it with `coswitch back`
- stay on staging and [borrow something from live](lanes.md): its variables, or only its Terraform workspace
- point a single tool at production. `coswitch lane terraform live` and `coswitch set terraform=live` change
  only the Terraform workspace, and ask because `shop-live` is marked. If a context that isn't marked used
  `live` too, they wouldn't ask. A value with the word `prod` in it, such as `eu-prod`, always asks
- type such a value beside another name, as in `coswitch use shop-staging terraform=live`, or
  `coswitch run shop-staging terraform=live -- terraform plan`

`coswitch back` also asks before it returns this terminal to any of these.

**What doesn't ask why** when you type it: a variable, a namespace or a region. `coswitch set
API_HOST=api.shop.test` goes ahead, although that address is the live one. If staging and live differ only in
things like these, go there with `coswitch use shop-live`, which asks.

`coswitch off` never asks. In a script nobody can answer, so give the reason with `--reason`, or it stops.

## Next

Your prompt can show that you're on live: [Know which terminal is on what](everyday.md#in-your-prompt).
