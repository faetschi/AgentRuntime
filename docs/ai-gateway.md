# AI gateway

**Goal:** each team has a monthly AI budget, in money, in tokens or both. You see what it costs, and teams can also use OpenAI, Gemini, Azure or your own AI server.

**You need it only for that.** For one OpenCode or Anthropic key, [AI keys and models](ai-keys.md) is enough.

The gateway is the program [Bifrost](https://github.com/maximhq/bifrost), an extra service that is off at first. It holds the real keys of the AI providers. For each team you make a **virtual key** in it, with allowed models and a budget. AgentRuntime sends the team's requests to the gateway with that virtual key. [Why Bifrost](proposals/ai-gateway.md)

## 1. Start it

Add this to `.env`, with two secrets from `openssl rand -hex 32`:

```bash
COMPOSE_PROFILES=gateway
AGENTRUNTIME_GATEWAY_PASSWORD=...
AGENTRUNTIME_GATEWAY_KEY=...
```

The password has at least 16 characters, the key at least 32. **Keep the key:** it encrypts the stored provider keys, and without it they are lost.

Run the [start command](reference.md#start-command) again. **You should see** a fifth healthy container, `agentruntime-gateway`.

## 2. Set it up on its own page

The gateway's page listens on the server's own address only. Never publish its port. From your computer:

```bash
ssh -L 8090:127.0.0.1:8090 you@your-server
```

Open <http://localhost:8090> and log in as `admin` with the password from `.env`.

### Add the AI providers

Go to **Models → Model Providers → Add New Provider**, then **Add Key** with the real key.

| You want | Add in the gateway | Its name for step 3 |
|---|---|---|
| Claude | Provider Anthropic | `anthropic` |
| GPT and Codex models | Provider OpenAI | `openai` |
| Gemini | Provider Gemini | `google` |
| Azure AI Foundry | Custom provider `azure`, OpenAI-compatible, address `https://<resource>.openai.azure.com/openai` | `azure/<deployment>` |
| OpenCode Zen | Custom provider `zen`, OpenAI-compatible, address `https://opencode.ai/inference/openai` | `zen/<model>` |
| Your own AI server or LiteLLM | Custom provider, OpenAI-compatible, its address without `/v1`. If it is in the company network, allow private network access for it. | `<name>/<model>` |

**For a custom provider, do this too,** or every request to it is refused. It is the last entry in the list, "Custom provider...", with the base format OpenAI.

1. Open it and choose **Edit Provider Config**.
2. Open the tab **Passthrough**. On a normal screen it is hidden: click the number at the right end of the tabs.
3. Set **Allowed routes** to **Custom**, add `POST` with `/v1/chat/completions`, and save.
4. Set its prices under **Models → Pricing Overrides**, or use a [token limit](#limit-money-tokens-or-both). Without a price, no budget in money stops it.

### Make a virtual key for each team

Open <http://localhost:8090/workspace/governance/virtual-keys> and choose **Add Virtual Key**. Pick its providers and models, and [its limits](#limit-money-tokens-or-both).

Turn on **Align to calendar cycle** if the limits should start again on the first of the month (midnight UTC). Otherwise they start again every 30 days, counted from their creation.

Copy the virtual key.

### Limit money, tokens or both

A virtual key can have a budget in money, a token limit, or both. What is used up first stops the key.

| The team uses | Set |
|---|---|
| Only models with a price: Claude, GPT, Gemini | A budget in money |
| A custom provider whose prices you don't know | A token limit |
| Both, or very new models | Both |

- **Money:** under **Budget Configuration**, in US dollars.
- **Tokens:** under **Rate Limiting Configuration → Maximum Tokens**. Take the field for the whole key, not the one inside a provider. Also choose the period beside it, such as monthly: at first it says **Hourly**.

**How many tokens?** Divide the money you would allow by the model's price for input. For $200 and a model at about $1 for a million input tokens, set 200 million: `200000000`. For a weekly limit, divide that by about four. Most tokens of an agent are input. Look at the use after a week and correct it.

All tokens count the same: input, output, thinking, and also input that the provider reads from its cache and sells cheaper. So the key usually stops before $200 is spent. Agents send the whole chat again with each step, so the number grows faster than you may expect.

**On the 31st, a monthly token limit that follows the calendar does not stop anyone.** That is a mistake in Bifrost 2.10.0. If that day matters, choose weekly, or leave **Align to calendar cycle** off. Budgets in money are not affected.

## 3. Tell AgentRuntime

On the server, with the short form [`ark`](reference.md#short-forms):

```bash
ark add legal --gateway --use anthropic --use openai   # asks for the virtual key
ark assign legal legal                                 # key "legal" for the instance "legal"
```

Give one `--use` for each name from the table above. One key may serve several instances.

Stop the instance and open it again. **You should see** the new models in Pi Roam, and the key with its budget on the admin page under **AI keys**.

For `anthropic`, `openai` and `google`, Pi Roam shows **its whole list**. If someone picks a model that the virtual key doesn't allow, the gateway answers with a message. Other providers appear as `gw-<name>`, with exactly the models you named.

## Budgets and costs

- **Costs are estimates. The provider's bill is what counts.**
- When a budget or token limit is used up, requests are refused until it starts again. The request that crosses the line still runs, and so do others already running. Pi Roam shows the gateway's message: "Budget exceeded", or "token limit exceeded (442/400, resets every 1M)", where `1M` is one month. For tokens it tries again for some seconds first.
- To change a budget, use the gateway's page. AgentRuntime only shows it, under **AI keys**: what is used, the limit, and when it starts again.
- **A model without a price costs nothing in the gateway's numbers, so money never stops it. Only a token limit does.** That is the case for custom providers until you set prices, and for models newer than the price list.
- The admin page warns about such models if the key has a budget in money and no token limit covers them. It says "may have no price", because it only sees what a model has cost so far. For a custom provider it says so until the model was used once in the period. It also says so for a model with the price 0.
- **A budget in money for a single provider or model only:** then the gateway does not say what each model has cost. The warning stays for every model of a custom provider, also one with a price, and a new Claude, GPT or Gemini model without a price gets none.
- A program that streams Chat Completions through the gateway must send `"stream_options": {"include_usage": true}`. Otherwise it is refused, because its use could not be counted. Pi Roam always sends it.

### Show euros

The gateway counts in US dollars. To see euros on the admin page, put your own rate into `.env`, and run the [start command](reference.md#start-command) again:

```bash
AGENTRUNTIME_EUR_PER_USD=0.92   # one US dollar is 0.92 euros
```

Only the display changes: budgets stay in dollars on the gateway's page. AgentRuntime never looks up a rate, so correct yours from time to time.

### Where the prices come from

AgentRuntime brings a price list for Anthropic, OpenAI and Gemini, so budgets hold from the first request. The gateway then downloads the current list from `getbifrost.ai` when it starts and once a day.

If it can't reach that site, it keeps the prices it has, **and they only change when you change them**. `docker logs agentruntime-gateway` then says `failed to fetch pricing from URL`.

**Your server uses a [company proxy](company-network.md#the-way-out)** that lets `getbifrost.ai` through: the download uses it. But Bifrost first looks the name up on this server and gives up if that fails. In that case give it any address, and the proxy finds the real one. Save this as `deploy/gateway-names.yml`, and add `-f deploy/gateway-names.yml` after the other `-f` in the start command, every time:

```yaml
services:
  gateway:
    extra_hosts: ["getbifrost.ai:192.0.2.1"]
```

**No access at all:** renew the list by hand, about once a month and when a new model comes out. On a computer with internet access:

```bash
curl -fo prices.json https://getbifrost.ai/datasheet
```

Copy it over `deploy/gateway/prices.json` on the server. Then:

```bash
chmod 644 deploy/gateway/prices.json
docker restart agentruntime-gateway
docker logs --since 2m agentruntime-gateway 2>&1 | grep unmarshal
```

The last command must show nothing. Otherwise the file is damaged.

Before the next update of AgentRuntime, run `git checkout deploy/gateway/prices.json`, or `git pull` may refuse. Afterwards, copy your list there again if it is newer.

## What is stored about people

- For each request: time, virtual key, provider, model, status, duration, tokens and cost. **Not** prompts, answers or tool results. Don't turn content logging on without an agreement.
- Single requests are deleted after 90 days (`log_retention_days` in `deploy/gateway/config.json`). Totals for each virtual key stay.
- The gateway sees the virtual key, not the instance or the person. But a virtual key for a personal instance shows **one person's usage**. In many countries the works council or the data protection officer must be involved before you evaluate that.

## Keep it safe

- **The gateway can reach your company network** and the whole internet. Only its admin can point it somewhere, so guard that password.
- Instances, `edge` and the internet can't reach the gateway. Only `egress` can.
- The [nightly backup](backup.md) saves its data.
- Its version is pinned in `deploy/docker-compose.yml`. Read its release notes and back up before you change it.
- According to its settings page, it always blocks cloud metadata addresses. We have not tested that.

## Where next

- [When the AI doesn't answer](troubleshooting.md#the-ai-does-not-answer)
- [How it works](how-it-works.md)
