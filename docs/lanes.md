# Lanes

Every line of a context is a lane, and every lane works the same way: it is shown, checked, switched alone,
taken from another context and put back.

`coswitch plugin` lists the ones you have.

| Lane | In one line | What it changes |
| --- | --- | --- |
| variables | `API_URL: https://...` | that variable |
| secrets | `secrets: {DB_PASSWORD: item}` | that variable, [from the keychain](secrets.md) |
| git | `git: ada@client-a.example` | who commits, the SSH key and the signing key |
| node, python, go | `node: "22"` | `PATH`, to a version pyenv, uv, mise, nvm, fnm or Homebrew installed |
| venv | `venv: ~/work/shop/.venv` | `VIRTUAL_ENV` and `PATH` |
| docker | `docker: colima` | `DOCKER_CONTEXT` |
| terraform | `terraform: staging` | `TF_WORKSPACE`, for Terraform and OpenTofu |
| pulumi | `pulumi: acme/shop/dev` | `PULUMI_STACK`, and where the state lives |
| postgres | `postgres: client-a` | `PGSERVICE`, a service of `~/.pg_service.conf` |
| github | `github: ~/.config/gh-work` | `GH_CONFIG_DIR`, the account `gh` uses |
| gcloud | `gcloud: client-a` | the gcloud configuration, and the project if you say one |
| azure | `azure: ~/.azure-client-a` | `AZURE_CONFIG_DIR`, the sign-in `az` uses |
| claude | `claude: ~/.claude-work` | `CLAUDE_CONFIG_DIR`, the account Claude Code uses |
| aws | `aws: client-a` | the profile and region, [signed in](aws.md) |
| kubectl | `kubernetes: client-a` | the cluster and namespace, [for this terminal only](kubernetes.md) |

Missing one? [Add it](your-own-tools.md).

## Switch one alone

```sh
coswitch lane terraform sandbox      # a value of your own
coswitch take variables shop         # what another context has
coswitch set API_URL=http://localhost:4000
```

The other lanes stay where they are, and so does the file. On [Here](everyday.md), press `l`.

- **A value of your own is all the lane then has.** `coswitch lane git bob@b.example` drops the name and SSH key
  the context had, and says so. `coswitch set` changes one key and leaves the rest.
- **What you type wins, over a password in the keychain too.** `coswitch set DB_PASSWORD=mine` gives this
  terminal `mine`. It is not written to the file: to keep it, `coswitch secret set DB_PASSWORD -c client-a`.
- **A lane from a context that asks why keeps asking,** also after you change a value of it, until you put it
  back. `coswitch back` asks before it brings such a lane back, and an expiry that would have to turns
  coswitch off instead.
- `${context}` in a lane you take is the name of the context it comes from. Any other `${...}` follows this
  terminal.

## Keep it, or don't

```sh
coswitch save client-a-local         # this mix, as a new context
coswitch reset terraform             # that lane, as the context has it
coswitch back                        # undo the last change
```
