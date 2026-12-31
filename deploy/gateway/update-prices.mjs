// Renews prices.json from LiteLLM's price list (MIT licence): node deploy/gateway/update-prices.mjs <LiteLLM commit>
// Then write the commit and its date into third_party/README.md.
import { writeFileSync } from "node:fs";

const commit = process.argv[2];
if (!/^[0-9a-f]{40}$/.test(commit)) throw new Error("usage: node update-prices.mjs <full LiteLLM commit>");
const res = await fetch(`https://raw.githubusercontent.com/BerriAI/litellm/${commit}/model_prices_and_context_window.json`);
if (!res.ok) throw new Error(`${res.status} ${res.url}`);
const providers = ["anthropic", "openai", "gemini"]; // Bifrost's names for them
const rows = Object.entries(await res.json())
	.filter(([, row]) => providers.includes(row.litellm_provider))
	.map(([model, row]) => [model, { provider: row.litellm_provider, ...Object.fromEntries(Object.entries(row).filter(([k]) => /cost|^mode$|^max_(in|out)put_tokens$/.test(k))) }])
	.sort(([a], [b]) => (a < b ? -1 : 1));
for (const p of providers) if (!rows.some(([, r]) => r.provider === p && r.input_cost_per_token > 0 && r.output_cost_per_token > 0)) throw new Error(`no prices for ${p}: has the format changed?`);
// One model per line, so that a diff shows whose price changed.
writeFileSync(new URL("prices.json", import.meta.url), `{\n${rows.map(([m, r]) => `${JSON.stringify(m)}: ${JSON.stringify(r)}`).join(",\n")}\n}\n`);
console.log(`${rows.length} models`);
