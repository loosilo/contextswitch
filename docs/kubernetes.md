# Give each terminal its own cluster

`kubectl config use-context` moves every terminal you have open. Look away for a minute, and the window you left
on staging is on production.

With contextswitch the cluster belongs to the terminal. You type `coswitch use bakery`, and kubectl in this
terminal goes to the bakery's cluster while the others stay on theirs. The cluster is one of many things that
can stand under such a name: a password, the email on your commits, a Node version, a tool of your own move
along with it. If you don't have it yet, [make a first switch](start.md), and come back to add the cluster.

## Name the clusters

`coswitch edit` opens the file with your names. Careful with one word here. coswitch calls your name, with the
settings under it, a **context**, and kubectl has contexts too. Below, `bakery` is the name you type, and
`bakery-staging` is one that `kubectl config get-contexts` shows:

```yaml
contexts:
  bakery:
    kubernetes:
      context: bakery-staging
      namespace: orders
  museum:
    kubernetes: museum-dev
```

Now one terminal goes to the bakery:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.config/coswitch ~/.kube && awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/kubernetes.md" > ~/.config/coswitch/config.yaml
cat > ~/.kube/config <<'Y'
apiVersion: v1
kind: Config
clusters:
- {name: bakery-staging, cluster: {server: "https://k8s.bakery.test"}}
- {name: museum-dev, cluster: {server: "https://k8s.museum.test"}}
contexts:
- {name: bakery-staging, context: {cluster: bakery-staging, user: ada}}
- {name: museum-dev, context: {cluster: museum-dev, user: ada}}
current-context: museum-dev
users:
- {name: ada, user: {token: made-up}}
Y
-->
```console
$ kubectl config current-context
museum-dev
$ coswitch use bakery
Switched to bakery
  kubectl    bakery-staging  was museum-dev
  namespace  orders
$ kubectl config current-context
bakery-staging
```

And in the terminal beside it, nothing changed:

<!-- run -->
<!-- setup
mkdir -p ~/.kube
cat > ~/.kube/config <<'Y'
apiVersion: v1
kind: Config
clusters:
- {name: museum-dev, cluster: {server: "https://k8s.museum.test"}}
contexts:
- {name: museum-dev, context: {cluster: museum-dev, user: ada}}
current-context: museum-dev
Y
-->
```console
$ kubectl config current-context
museum-dev
```

`coswitch back` undoes the switch. helm, k9s and anything else that reads `KUBECONFIG` go along. The terminal
gets a small file of its own, and your `~/.kube/config` is never edited.

<a id="namespaces"></a>

## Move to another namespace

```sh
coswitch set namespace=payments
```

It asks whether kubectl should move to it. Press Enter for yes. Then kubectl in this terminal uses `payments`,
the saved context keeps `orders`, and `coswitch back` returns to it.

<a id="no-cluster-at-all"></a>

## Reach no cluster at all

A context that says nothing about Kubernetes leaves kubectl where it was. For work where nothing should reach a
cluster, say so:

```yaml
contexts:
  writing:
    kubernetes: ""
```

kubectl then answers that it has nowhere to go, and that's what you wanted. A namespace doesn't change that,
whether it's written here or in a context this one [builds on](environments.md).

<a id="eks"></a>

## Clusters on EKS

If you sign in to AWS with SSO, [`coswitch discover`](aws.md#you-sign-in-with-sso-and-have-many-accounts) finds
the clusters along with your accounts. An account with one cluster gets one context for each of your roles. If
it has several, each cluster gets its own, with the cluster's name at the end, so the name you type decides
which one you're on.

To sign in to such a cluster, kubectl uses this terminal's AWS profile when that profile is in the cluster's
account, and otherwise the one `discover` found the cluster with.

## When a variable of yours needs the namespace

A line like `APP_NAMESPACE: ${kubernetes.namespace}` in a context gives your own programs the namespace too.
That is why `coswitch set namespace=payments` asks: you may want your programs to move and kubectl to stay. In a
script it moves kubectl without asking. To settle it for good, there are two settings inside `kubernetes:`:

| Setting | What it does |
| --- | --- |
| `kubectl_namespace: orders` | kubectl stays on `orders`, even when you change `namespace` |
| `kubectl: false` | the namespace is for your variables only, and kubectl is left alone |

`k8s:` and `kube:` mean `kubernetes:`.

## Next

If one of them is production: [Be asked before production](production.md).
