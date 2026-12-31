// Renews prices.json from LiteLLM's price list (MIT licence): node deploy/gateway/update-prices.mjs <LiteLLM commit>
// Then write the commit and its date into third_party/README.md.
import { writeFileSync } from "node:fs";

const commit = process.argv[2];
if (!/^[0-9a-f]{40}$/.test(commit)) throw new Error("usage: node update-prices.mjs <full LiteLLM commit>");
const res = await fetch(`https://raw.githubusercontent.com/BerriAI/litellm/${commit}/model_prices_and_context_window.json`);
if (!res.ok) throw new Error(`${res.status} ${res.url}`);
const providers = ["anthropic", "openai", "gemini"]; // Bifrost's names for them
const list = await res.json();
// Corrections by hand, from the providers' price pages. Check them at every renewal.
list["gemini-flash-latest"] = list["gemini/gemini-flash-latest"] = list["gemini/gemini-3.8-flash"]; // theirs lack the 2027 prices
list["claude-opus-5-6"].provider_specific_entry.fast = 2; // missing in LiteLLM
// Bifrost reads neither of these two fields of LiteLLM's, so their prices go into the fields it does read.
function forBifrost({ scheduled_pricing, provider_specific_entry: { us, fast } = {}, ...row }) {
	// Announced prices count at once: too high until their day, never too low after it.
	// shortcut: an announced cut would count too low until its day; look at the diff.
	Object.assign(row, scheduled_pricing?.at(-1));
	if (us) row.inference_geo_us_multiplier = us;
	if (fast) for (const k of ["input_cost_per_token", "output_cost_per_token", "cache_read_input_token_cost", "cache_creation_input_token_cost", "cache_creation_input_token_cost_above_1hr"]) row[`${k}_fast`] = row[k] * fast;
	return row;
}
const rows = Object.entries(list)
	.filter(([, row]) => providers.includes(row.litellm_provider))
	.map(([model, row]) => [model, { provider: row.litellm_provider, ...Object.fromEntries(Object.entries(forBifrost(row)).filter(([k]) => /cost|multiplier_(us|eu)$|us_multiplier$|^mode$|^max_(in|out)put_tokens$/.test(k))) }])
	.sort(([a], [b]) => (a < b ? -1 : 1));
for (const p of providers) if (!rows.some(([, r]) => r.provider === p && r.input_cost_per_token > 0 && r.output_cost_per_token > 0)) throw new Error(`no prices for ${p}: has the format changed?`);
// One model per line, so that a diff shows whose price changed.
writeFileSync(new URL("prices.json", import.meta.url), `{\n${rows.map(([m, r]) => `${JSON.stringify(m)}: ${JSON.stringify(r)}`).join(",\n")}\n}\n`);
console.log(`${rows.length} models`);
