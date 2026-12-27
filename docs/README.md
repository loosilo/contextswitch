# contextswitch docs

You work on more than one thing in a terminal: two clients, a thesis and a job, or the test version and the live
version of one app. Each has its own addresses, passwords, git email and versions, and the last one's are still
there when you start on the next.

contextswitch keeps what each one needs under a name, and the passwords in your system's keychain. Its command
is `coswitch`. You type the name, and the terminal you're in changes:

<!-- run: needs a keychain -->
<!-- setup
eval "$(coswitch init bash)"
printf 'DB_NAME=bakery\nDB_PASS=plum-tart\n' > bakery.env && coswitch secret import bakery.env -c bakery
printf 'DB_NAME=museum\n' > museum.env && coswitch secret import museum.env -c museum
coswitch use bakery
-->
```console
$ coswitch use museum
Switched to museum
  DB_NAME    museum  was bakery
  DB_PASS    not set  was ••••••
```

Your other terminals stay where they were, and `coswitch back` undoes it. Such a name, with all that's kept
under it, is called a **context**.

**New here?** [Make your first switch](start.md) installs it, in zsh or bash on macOS and Linux, and takes you
there and back.

## Learn it

- [Make your first switch](start.md): two projects, a name for each, and back again
- [Keep two clients apart](projects.md): a folder, an address and a git email for each
- [Know which terminal is on what](everyday.md): the name in your prompt, and one screen with everything

## Do one thing

- [Get passwords out of your files](secrets.md): turn a `.env` file into a context
- [Commit under the right address](git.md): email, SSH key and GitHub account
- [Go from local to staging and live](environments.md): write only what differs
- [Be asked before production](production.md): it asks you why, and puts you back after an hour
- [Change one thing for now](lanes.md): and leave the rest of a context alone
- [Switch Node, Docker, Terraform and more](tools.md): one line for each tool it knows
- [Add a tool that isn't listed](your-own-tools.md): any tool that reads a variable
- [Use it in scripts, cron and on servers](scripts.md): where nobody is there to type a name
- [Give each terminal its own AWS account](aws.md)
- [Give each terminal its own cluster](kubernetes.md)

## Look it up

- [Every setting](contexts.md): what a context can hold, and how to write it
- [Every command](commands.md): what to type for what you want
- [A message on your screen](troubleshooting.md): what it means and what to do
- [Update or remove it](update-remove.md): or go back to an earlier version
- [How to stop committing with the wrong email](compared.md): with git alone, and which tool to pick when more
  has to change
