# Kubernetes

```yaml
contexts:
  client-a:
    kubernetes: client-a                          # a kube context you have
  client-b:
    kubernetes: {context: client-b, namespace: orders}
```

`kubectl config use-context` moves every terminal that reads `~/.kube/config`. This moves one. The terminal gets
a small kubeconfig of its own, and helm, k9s and anything else that reads `KUBECONFIG` follow. Yours is never
edited.

`k8s:` and `kube:` work as names too.

## Namespaces

```sh
coswitch set namespace=payments
```

It asks whether kubectl should move with it, or only your own variables that refer to
`${kubernetes.namespace}`. In a script it moves kubectl without asking. `kubectl_namespace` pins the one kubectl
uses.

## No cluster at all

A context that says nothing about Kubernetes leaves kubectl as it was. To make sure nothing reaches a cluster:

```yaml
  writing:
    kubernetes: ""
```

That holds whatever namespace the context sets or gets from its parent.

`kubectl: false` under `kubernetes:` keeps the namespace for your variables and leaves kubectl alone.

## EKS

[`coswitch discover`](aws.md) finds your clusters. kubectl signs in with this terminal's AWS profile when that
profile is in the cluster's account.
