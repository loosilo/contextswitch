# AWS

```yaml
contexts:
  client-a:
    aws: client-a                                 # a profile of ~/.aws/config
  client-b:
    aws: {profile: client-b, region: eu-west-1}
```

If the profile signs in with SSO and its token has expired, the switch signs you in first.

## A context for every account

With AWS SSO you don't write them. `discover` makes a context for every role of every account, with the
account's EKS clusters:

```sh
coswitch discover --dry-run    # look first
coswitch discover              # see the plan, say yes once
```

It needs the [AWS CLI v2](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html) and an
`[sso-session]` in `~/.aws/config`; `aws configure sso-session` makes one.

- It looks for clusters in the session's region. `--region`, or `regions` under `discover:` in your contexts
  file, looks elsewhere.
- An account with `prod` or `production` as a word of its name gets `confirm: true`.
- `--dry-run` changes none of your files, though it may sign you in first.
- With `--yes` or `--json`, or without a terminal, it writes without asking.
- Run it again when accounts are added. Your names stay, and a context you deleted stays deleted.
- `coswitch discover --undo` puts back the files from before the last run, unless you have edited them since or
  still use a profile it would remove.

It writes your contexts, `~/.config/coswitch/eks.kubeconfig` and one marked block of `~/.aws/config`. Your own
profiles are left alone.

## What a profile unsets

Some variables make an AWS tool act as someone else even with `AWS_PROFILE` set. A context with a profile unsets
these while it lasts, and `off` gives them back:

| Variable | Why |
| --- | --- |
| `AWS_DEFAULT_PROFILE` | boto3 reads it before `AWS_PROFILE` |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` | keys, used instead of the profile |
| `AWS_ACCESS_KEY`, `AWS_SECRET_KEY` | the same keys, under names Go also reads |
| `AWS_ROLE_ARN`, `AWS_WEB_IDENTITY_TOKEN_FILE` | a web identity role, taken over the profile |
| `AWS_BEARER_TOKEN_BEDROCK` | an Amazon Bedrock key, used for Bedrock instead of the profile |

`AWS_REGION` and `AWS_DEFAULT_REGION` stay, because you may have set them on purpose. If one differs from the
profile's region, the switch says so.

Using [aws-vault](https://github.com/ByteNess/aws-vault) or [Granted](https://github.com/fwdcloudsec/granted)?
Keep them, and leave `aws` out of those contexts.
