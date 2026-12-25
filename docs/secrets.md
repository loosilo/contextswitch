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

## Bring your .env

```sh
coswitch secret import .env -c client-a
coswitch secret ls
```

`import` stores every line of the file. Once `ls` shows them, delete the file.

## What is hidden

Values from the keychain show as `••••••` everywhere, and so do variables named like a secret, such as
`API_TOKEN`, and anything that refers to one. A password under another name, say inside `DATABASE_URL`, is
shown as written unless you store it this way too.

[SECURITY.md](../SECURITY.md) lists every file coswitch reads and writes.

On Linux this needs `secret-tool` and a running Secret Service, such as GNOME Keyring or KWallet.
