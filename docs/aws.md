# Give each terminal its own AWS account

Every command needs `--profile`, or a variable you set an hour ago and forgot. With contextswitch the terminal
has the account. You type a name, `coswitch use bakery`, and this terminal is in the bakery's account. The
terminal beside it stays where it is.

An AWS account is only one of the things a name can hold. It can stand next to a database address, a password,
the email on your commits, or a tool of your own. You don't need any other cloud, and if you have one, that goes
under the name as well. If you don't have it yet, [install it and make a first switch](start.md), then come
back here to add AWS.

## You have profiles

`coswitch edit` opens the file with your names. Such a name, with the settings under it, is called a
**context**. Give each the profile it should use, and a region if it should differ from the profile's:

```yaml
contexts:
  bakery:
    aws: bakery
  museum:
    aws:
      profile: museum
      region: us-east-1
```

Then switch, and ask the AWS CLI itself where it would go. The `bakery` profile is in `eu-west-1`:

<!-- run -->
<!-- setup
git config --global user.name Ada && git config --global user.email ada@home.example
eval "$(coswitch init bash)"
mkdir -p ~/.aws ~/.config/coswitch && awk '/^```yaml/{n++;f=n==1;next}/^```/{f=0}f' "$DOCS/aws.md" > ~/.config/coswitch/config.yaml
printf '[default]\nregion = eu-central-1\n\n[profile bakery]\nregion = eu-west-1\n\n[profile museum]\nregion = us-east-1\n' > ~/.aws/config
printf '[bakery]\naws_access_key_id = made-up\naws_secret_access_key = made-up\n\n[museum]\naws_access_key_id = made-up\naws_secret_access_key = made-up\n' > ~/.aws/credentials
-->
```console
$ aws configure get region
eu-central-1
$ coswitch use bakery
Switched to bakery
  AWS        bakery
$ aws configure get region
eu-west-1
```

`aws sts get-caller-identity` asks AWS which account you are. `coswitch back` returns this terminal to where it
was. Your `~/.aws/config` isn't changed by a switch.

If the profile signs in with SSO and its sign-in has expired, the switch signs you in first.

<a id="a-context-for-every-account"></a>

## You sign in with SSO, and have many accounts

If you open a page in the browser to sign in to AWS, you don't have to write anything down. Look first:

```sh
coswitch discover --dry-run
```

That signs you in if needed, and prints a plan: a context for each role you have in each account, with the
account's EKS clusters. None of your files is changed. When you like the plan:

```sh
coswitch discover
```

It shows the plan again and asks once. Then `coswitch use` and the start of an account's name is all you type.

It needs the [AWS CLI v2](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html) and an
`[sso-session]` in `~/.aws/config`. If you have none, `aws configure sso-session` makes one.

- **Production is marked for you.** An account with `prod` or `production` as a word of its name gets a context
  that [asks you for a reason](production.md) before it switches.
- **An account with several clusters** gets a context for each, with the cluster's name at the end. You choose
  by the name you switch to.
- **New accounts:** run it again. The names you changed stay, and contexts you deleted stay deleted.
- **Clusters somewhere else:** it looks in the session's region. `--region`, or `regions` under `discover:` in
  your contexts file, looks elsewhere.
- **You don't like the result:** `coswitch discover --undo` puts the files back as they were before the last
  run. It refuses if you've edited them since, or if this terminal or a context still uses a profile it would
  remove.
- **In a script it writes without asking.** `--yes` and `--json` don't ask either.

It writes your contexts, `~/.config/coswitch/eks.kubeconfig`, and one marked block in `~/.aws/config`. Profiles
you made yourself are left alone.

<a id="what-a-profile-unsets"></a>

## Still the wrong account

Some variables make an AWS tool act as somebody else, whatever profile you name. While a context has a
profile, coswitch takes these out, and gives them back when you leave:

- `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN` are keys, used in place of the profile.
- `AWS_ACCESS_KEY` and `AWS_SECRET_KEY` are older names for the same keys, which tools written in Go still read.
- `AWS_DEFAULT_PROFILE` is what boto3 reads before `AWS_PROFILE`.
- `AWS_ROLE_ARN` and `AWS_WEB_IDENTITY_TOKEN_FILE` make the tool take on a role of their own (a web identity
  role), whatever the profile says.
- `AWS_BEARER_TOKEN_BEDROCK` is a key for Bedrock, used there in place of the profile.

`AWS_REGION` and `AWS_DEFAULT_REGION` stay, since you may have set them on purpose. If one differs from the
profile's region, the switch says so.

If something set one of them after you switched, [here is how to find
it](troubleshooting.md#the-wrong-aws-account).

If you use [aws-vault](https://github.com/ByteNess/aws-vault) or
[Granted](https://github.com/fwdcloudsec/granted), keep them for AWS and leave the `aws` line out. The context
still switches everything else.

## Next

[Give each terminal its own cluster](kubernetes.md), or [be asked before production](production.md).
