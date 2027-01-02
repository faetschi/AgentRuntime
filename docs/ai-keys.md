# AI keys and models

**Goal:** the agents in every instance answer, and you decide whose key pays.

**You need** a running AgentRuntime, and an API key for OpenCode or Anthropic. For OpenAI, Gemini, Azure or your own AI server, or for budgets, go to [AI gateway](ai-gateway.md) instead.

## How it works

Each instance uses **one** key. One key can serve many instances. The key never enters an instance: AgentRuntime's `egress` service adds it to each AI request on the way out.

| You want | Use |
|---|---|
| One key for everyone | The [default key](#one-key-for-everyone) |
| A key for one team, or shared by some teams | A [named key](#a-key-for-a-team) |
| A person or team that brings their own plan | [No company key](#an-instance-with-its-own-plan) |
| Budgets and costs per team, or other AI providers | The [AI gateway](ai-gateway.md) |

## One key for everyone

This works with OpenCode. Put the key into `.env` and run the [start command](reference.md#start-command) again:

```bash
OPENCODE_API_KEY=...
#AGENTRUNTIME_OPENCODE_PLAN=zen
```

OpenCode has two plans. If your key is for OpenCode Go and not for OpenCode Zen, change the second line to `AGENTRUNTIME_OPENCODE_PLAN=go`, without the `#`.

Stop instances that are running and open them again. **You should see** OpenCode's models in Pi Roam, and an agent that answers.

OpenCode can also [limit what each of your keys and people spend](https://opencode.ai/docs/console/budgets/).

## A key for a team

On the admin page: **AI keys → New key**, then choose it on the instance's page. Or by command, with the short form [`ark`](reference.md#short-forms):

```bash
ark add research --provider anthropic     # asks for the key
ark assign it research
ark assign legal research                 # the same key for a second team
ark list
```

The providers are `opencode` (if you name none), `opencode-go` and `anthropic`.

**You should see** in the list which instances use which key. Check the instance's ID there: the command accepts a typo, and the real instance then keeps its old key.

- `ark add` with an existing name **replaces** that key, at once and for everyone who uses it.
- After a change to another provider, or to no key, stop the instance and open it again. Otherwise it shows the wrong models.
- `ark assign legal default` goes back to the default key.
- To delete a key by command, first give its instances another one. Deleting it on the admin page gives them `none`, not the default key, as that could cost money.

A key you type on the admin page passes once through Caddy and `edge`, the services people can reach. They don't store or log it. If you don't want that, use the command.

## An instance with its own plan

```bash
ark assign alice none
```

Someone in the instance then adds the plan in Pi Roam, under **Models → Add provider**. That key is stored **inside** the instance, where its members' agents could read it.

You need this command only if a default key is set. Without one, every instance without a named key works like this.

ChatGPT, Codex, Claude Pro or Max and Google AI Ultra are personal sign-ins, not API keys. Use them only in a personal instance, and check the provider's terms. Pi Roam offers these sign-ins. We have not tested them here.

## Choose the model for new chats

Pi Roam picks a model by itself. To choose another one for everyone, set this in `.env` and run the start command again:

```bash
AGENTRUNTIME_DEFAULT_MODEL=anthropic/claude-haiku-5-5
```

The first part is the provider: `opencode`, `opencode-go`, `anthropic`, or what a [gateway key](ai-gateway.md#3-tell-agentruntime) names. Each instance takes it at its next start.

- **Check the name.** A typo is not noticed, and new chats then get no answer.
- It replaces the default that people chose, once. What they choose later stays. The same happens whenever the model changes that an instance gets from this setting.
- Instances whose key has another provider, or that have their own plan, use Pi Roam's own choice.
- It also sets the thinking level to medium.
- If you empty the setting, the last model stays until someone changes it in Pi Roam.

## Keep the keys safe

- The keys are in the Docker volume `agentruntime_keys`. The [nightly backup](backup.md) saves it. **If it is lost, every instance falls back to the default key.**
- The `egress` log shows which key each request used, never the key itself.
- Teams that share one key are not fully separate. Someone who learns the hard-to-guess ID of a file or chat that another team stored at the AI provider may reach it. Give teams that must be strictly separate their own keys.

## Where next

- [AI gateway](ai-gateway.md): budgets and more providers
- [When the AI doesn't answer](troubleshooting.md#the-ai-does-not-answer)
