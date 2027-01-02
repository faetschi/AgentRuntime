# An AI gateway behind egress: Bifrost or LiteLLM?

This is the decision and its reasons. To set the gateway up, read [AI gateway](../ai-gateway.md).

Tested on 2026-12-29 with fake providers. No real keys, no real AI requests.

## Recommendation

**Use Bifrost, as an optional service, and only through its "passthrough" routes.** `egress` stays as simple as it is. Costs, budgets, model lists and the request log come from the gateway.

A gateway sits in the middle of every conversation, so the first question is whether it changes anything. Bifrost's passthrough routes did not: the provider got exactly the bytes Pi Roam's AI library sent, in all four API styles. That decided it.

## What was compared

Bifrost 2.10.0 (one container, SQLite) and LiteLLM 1.115.1 (container plus PostgreSQL), both pinned by digest. Each has two kinds of route: **translating** (the gateway reads the request and writes a new one) and **passthrough** (it forwards the request).

| | Bifrost | LiteLLM |
|---|---|---|
| Faithful, translating routes | **No.** Halved `max_tokens`, removed the request for thinking summaries, replaced the Anthropic beta header, reordered Gemini history | Mostly. Same answers for Pi in all four styles. Drops unknown fields, the OpenAI beta header and `retry-after` |
| Faithful, passthrough routes | **Yes**, identical bytes | Identical bytes, but OpenAI requests were logged with **0 tokens and 0 cost**, so budgets miss them |
| Tool turn with Pi's AI library, four styles | Passed (passthrough) | Passed (translating) |
| Budget really stops requests | Yes, once it is exceeded (HTTP 402, clear text) | Yes, once it is exceeded (HTTP 422, clear text) |
| Allowed models per key | Yes | Yes |
| Model without a price | Costs nothing, so no budget in money applies. A price can be set. A token limit stops it (tested later, on 2027-01-02) | Same. Token limits not tested |
| Prompts and answers in the database | None found. Checked: with logging on, the test text was there | None found |
| Provider keys and virtual keys in the database | Not readable | Not readable |
| A virtual key can reach provider admin paths with the real key | By default **yes**. Closed with an allowlist per provider (tested: 403) | **Yes** on passthrough routes. No fix tried |
| Admin API without a password | Refused | Refused |
| Set up from files | Everything, also keys and budgets | Models only. Teams, keys and budgets through API or web page |
| Added time per request | about 2 ms | about 30 ms |
| 50 requests at once, 100 KB each | 1200 per second | 32 per second (one worker) |
| Memory idle / under load | 0.3 GB / 0.95 GB | 0.9 GB / 1.2 GB, plus the database |
| Image / start time | 0.5 GB / 12 to 15 s | 2.5 GB plus 0.4 GB / 22 s |
| Calls home seen | Its price list and news, from getbifrost.ai | A price list from GitHub |
| Licence | Apache-2.0. Paid: single sign-on, roles, audit log, content guardrails, clustering | MIT except an `enterprise/` folder. Paid: single sign-on above 5 users, key rotation, per-model budgets, audit log, more |
| Security record | 7 published advisories | Far more: 4 critical and 18 high since July 2026. Malicious PyPI packages in March 2026 |

## Why Bifrost

- It can be made to change nothing. LiteLLM can only do that on routes where it then miscounts OpenAI costs.
- One small container instead of two, and much faster.
- Fewer serious security problems so far.

## What speaks against it

- **It does far more than we need** (MCP, agents, voice, skills). All of that is more that can break. `egress` only lets model requests through, which hides most of it from instances.
- **It is young and moves fast.** Version 2 is new. Two of its advisories name a package with no fixed version: unauthenticated realtime (voice) routes, and provider addresses that reach internal hosts. The second needs admin access.
- **Its translating routes must not be used.** With every provider allowed all models, a Claude request even went to the OpenAI and Gemini fakes.
- **Prices come from the vendor's website.** Bifrost 2.10.0 doesn't even start the first time without it. So we bring a list of our own for the start, see [Where the prices come from](../ai-gateway.md#where-the-prices-come-from). Without the site, prices get old. Costs are estimates. The provider's bill counts.
- **Custom providers have no prices** (OpenCode, Azure, your own server). You set each price yourself, or only a token limit stops them.
- **A streamed Chat Completions request that doesn't ask for usage is not counted.** Pi Roam always asks. A script in an instance need not.
- **One admin password, no roles or audit log** in the free version.

## What was not tested

- Real providers, and Azure AI Foundry in particular. It is set up as an OpenAI-compatible custom provider, as Microsoft's documentation allows.
- OpenCode Zen and Go were played by a fake with the same paths.
- The web pages were not clicked through. Their API was.
- The comparison used Pi Roam's AI library (`pi-ai`). The full agent in a real instance was run with Bifrost only (`test/e2e`).
- Long-running behaviour, upgrades and restores of the gateway's database.
