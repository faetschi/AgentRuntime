# People, teams and rights

**Goal:** everyone opens the instances they should, and nobody else can.

**You need** a running AgentRuntime. All of this also works on the [admin page](operations.md#the-admin-page), except for making platform admins. The commands use the short form [`ar`](reference.md#short-forms).

## One instance per person, or one per team?

| | Personal instance | Team instance |
|---|---|---|
| Members | One | Several |
| Good for | Most people | A team that works on the same files and chats |
| What members see of each other | Nothing | Everything |

**People who share an instance must trust each other.** With the terminal or an agent, each of them can read and change all files in it, and give themselves every right in it. Different instances are separate: a container, a network and storage of their own. If in doubt, give each person an instance.

## Add a team

```bash
ar user add alice --display "Alice"
ar user add bob --display "Bob"

ar instance create it --name "IT"
ar member add it alice --admin
ar member add it bob
```

`user add` asks twice for a password of at least 12 characters. `it` is the instance's ID. It becomes part of the address and can't be changed later.

**You should see** Alice and Bob here:

```bash
ar member list it
```

When Bob logs in, he sees the instance IT and can open it. With [company login](company-login.md) you skip `user add`: people appear after their first login.

## Add a personal instance

```bash
ar instance create alice --name "Alice"
ar member add alice alice --admin
```

With company login, AgentRuntime can [do this at the first login](company-login.md#give-everyone-a-personal-instance).

## Roles

Each member has a role in each instance. On the server there is one more.

| Role | May |
|---|---|
| **User** | Work in the instance, and normally also change its shared settings |
| **Admin** | The same, and give roles and invite inside Pi Roam. Not affected by limited rights. |
| **Platform admin** | Use the admin page: people, instances, members, AI keys, audit log |

In commands, Admin is `--admin` and User is the default. Nobody in an instance can add plugins, except for [Maui](operations.md#another-look-maui), which comes with AgentRuntime.

To change someone's role, add them again with or without `--admin`.

### Platform admins

```bash
ar user admin alice on
```

She then sees an **Admin** link after logging in. For everyone else the admin page does not exist. `off` takes the role away, and `ar user list` shows who has it.

Only this command makes platform admins, so someone who steals a browser session can't make a lasting one. A platform admin can make themselves a member of any instance and then read it. The audit log records that.

## Limited rights for users

Use this when a team keeps changing shared settings or colleagues' chats **by accident**. It is off at first.

```bash
ar instance limited-users it on
```

It works within seconds, also for people who are working. Each User gets a project with their own name and lands there after opening the instance. In it they can do everything. Outside it they can read and take part.

| | Admin | User | User with limited rights | …in their own project |
|---|---|---|---|---|
| Change session defaults and agent tools | yes | yes | no | yes |
| Add, change or delete instructions and MCP servers | yes | yes | no | yes |
| Add an AI provider | yes | yes | no | yes |
| Start chats, make projects and documents | yes | yes | no | yes |
| Read and write in a colleague's shared chat | yes | yes | yes | yes |
| Rename, archive or delete a colleague's chat | yes | yes | no | yes |
| Give roles, invite | yes | no | no | yes |

What someone changes in their own project counts only for the chats in it.

**It protects from accidents, not from people.** Everyone in an instance still shares one computer account. With the terminal, the files or an agent, a User can still read and delete everyone's files, write `~/.config/pi/AGENTS.md`, which every colleague's agent reads, and give themselves more rights. Colleagues also see the shared chats in someone's project. For real separation, use one instance per person.

Good to know:

- In a colleague's shared chat, the AI answers them only if they write `@Pi` in the message.
- Nobody loses chats, projects or files when you switch it on or off. People keep full rights on what they wrote before. Shared settings they made stay in use, but then only an Admin can change them. They get these rights back when you switch it off, unless an Admin changed them meanwhile.
- Only an Admin can archive or delete what a User made outside a project before the switch.
- Pi Roam's first page, behind its logo, says "You can't start a session here". Pick your project there or in the sidebar.
- The project follows the person's display name until someone renames it in Pi Roam.
- If an Admin archives someone's project, it comes back. If an Admin deletes it, its chats are gone and a new, empty one is made. To get rid of a project for good, remove the person from the instance first. The files stay in `~/people`.
- A removed person's project stays, and is theirs again if they come back. A new account with the same user name gets a new project.
- If a project can't be made, the person gets a normal User's rights. `docker logs ar-i-<id>` then says `rights are therefore not limited`.
- An instance that has been running since before an update of AgentRuntime must be stopped once first.

## When someone leaves

| To | Run | What happens |
|---|---|---|
| Lock them out of everything, at once | `ar user disable bob` | Logged out. Can be enabled again with `ar user enable bob`. |
| Take them out of one instance | `ar member remove it bob` | They can't open it any more |
| Delete the account | `ar user delete bob` | The account and its roles are gone. Files and chats in the instances stay. |

All three restart the running instances concerned, so that nothing the person left running goes on. The others are back after about 10 seconds, but **running agent tasks are cut off**. Add `--no-restart` if someone just changes teams.

With company login, [also disable the account at your identity provider](company-login.md#when-someone-leaves). Someone who may still log in there comes back as a new person after you delete them here: disable them instead.

## Delete an instance

```bash
ar instance delete it
```

Nobody can open it any more, but **its files and backups stay on the server**. The command prints how to delete the files for good. It also prints the command that releases its AI key; the admin page does that by itself.

You can only use the same ID again with `--reuse`, because the new members could then read the old files.

## Where next

- [AI keys and models](ai-keys.md)
- [Company login](company-login.md)
- [All commands](reference.md#commands)
