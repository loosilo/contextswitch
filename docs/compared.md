# Next to other tools

| Tool | What it does | Pick it when |
| --- | --- | --- |
| [direnv](https://direnv.net) | Loads and unloads variables as you enter and leave a folder | Your setup follows the folder. contextswitch follows a name, and never switches on `cd` |
| [kubectx `-s`](https://github.com/ahmetb/kubectx#kubectx) | Starts a shell with one Kubernetes context; `-r` blocks writes | You only switch clusters, or you want writes blocked |
| [kubie](https://github.com/kubie-org/kubie#usage) | A context and namespace for each shell, and one command across many clusters | You only need Kubernetes |
| [ctx](https://github.com/vlebo/ctx) | Cloud accounts and clusters in one context, with VPNs, tunnels and secret managers | A VPN or a tunnel has to come up with the switch |

Pick contextswitch when what you switch is a mix: variables, secrets, an identity, versions, and tools nobody
else has heard of.

## What it doesn't do

- It doesn't stand between you and a command. `confirm` guards the switch; `kubectl --context` and
  `aws --profile` still go where you point them.
- It doesn't insist that lanes match. Mixing them is a feature.
- No fish or Windows yet, and no syncing between people: the file is yours to share.
