# Go from local to staging and live

One shop, running in three places. The code is the same, and the address, the log level, the password and the
Terraform workspace are not. contextswitch keeps what each place needs under a name. You type
`coswitch use shop-staging`, and the terminal you're in moves there: it says what changed, and your other
terminals stay where they were. ([Install it and make a first switch](start.md) if you haven't.)

## Write only what differs

Such a name, with the settings under it, is called a **context**. `coswitch edit` opens the file they are in:

```yaml
contexts:
  shop:
    API_HOST: localhost:4000
    LOG_LEVEL: debug
    git: ada@shop.example

  shop-staging:
    extends: shop
    API_HOST: staging.shop.test

  shop-live:
    extends: shop-staging
    API_HOST: api.shop.test
    LOG_LEVEL: null
```

`extends` starts from another context. `shop-staging` says nothing about git, so it has the shop's email. `null`
leaves something out: live has no `LOG_LEVEL`, so the app uses its own default.

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch && awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/environments.md" > ~/.config/coswitch/config.yaml
-->
```console
$ coswitch use shop
Switched to shop
  API_HOST   localhost:4000
  LOG_LEVEL  debug
  git        ada@shop.example
$ coswitch use shop-staging
Switched to shop-staging
  API_HOST   staging.shop.test  was localhost:4000
  LOG_LEVEL  debug
  git        ada@shop.example
$ coswitch use shop-live
Switched to shop-live
  API_HOST   api.shop.test  was staging.shop.test
  git        ada@shop.example
  LOG_LEVEL  not set  was debug
```

Each switch says what you have now, and after `was` what it replaced. `coswitch back` returns to the one before.
Change `git` in `shop`, and all three have it.

A tool can move along. Put a line `terraform: staging` under `shop-staging`, and the switch picks that Terraform
workspace too. [There are more tools](tools.md) it knows.

## Compare two of them

"It works on staging" is a good moment for this:

<!-- continue -->
```console
$ coswitch diff shop-staging shop-live
           shop-staging       shop-live
API_HOST   staging.shop.test  api.shop.test
LOG_LEVEL  debug              -
```

The first column is staging, the second is live, and a dash means it isn't there. What's the same in both is
left out.

## Passwords

Each place has its own. This asks for the one of staging and keeps it in your system's keychain:

```sh
coswitch secret set DB_PASS -c shop-staging
```

The same line with `-c shop-live` stores the other. Without that second one, `shop-live` would get staging's
password, since it `extends` `shop-staging`. If each place has a `.env` file, [import each under its
name](secrets.md) instead.

## Next

Live is one short line away now, for you and for your tired self. [Be asked before production](production.md).
