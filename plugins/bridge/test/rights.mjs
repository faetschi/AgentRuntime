// Who can change what. The table in docs/people.md is this one. limited.test.ts tries it on Pi Roam's test server, and
// test/e2e in a running instance, which gets this file on standard input. After a Pi Roam update with other rules, one of
// them fails: check then what limited rights still protect.

import { randomUUID } from "node:crypto";
import * as v1 from "@earendil-works/pi-roam/v1";
import { InstructionsKind } from "@earendil-works/pi-roam/v1/prompt";
import { McpServerKind } from "@earendil-works/pi-roam/v1/mcp";
import { AgentConversation, SessionDefaultsKind, SessionWorkspace } from "@earendil-works/pi-roam/v1/sessions";
import { CodingToolsKind } from "@earendil-works/pi-roam/v1/tools";

const ctx = v1.BACKGROUND_CONTEXT;
const PROJECT = "pi.coding.project";
const DOCUMENT = "pi.markdown-documents.document";

/** An admin and a user at the top; someone with limited rights at the top, and in their own project. */
export const TABLE = {
	"change session defaults": { admin: true, user: true, limited: false, own: true },
	"switch an agent tool": { admin: true, user: true, limited: false, own: true },
	"add instructions": { admin: true, user: true, limited: false, own: true },
	"change instructions": { admin: true, user: true, limited: false, own: true },
	"delete instructions": { admin: true, user: true, limited: false, own: true },
	"add an MCP server": { admin: true, user: true, limited: false, own: true },
	"change an MCP server": { admin: true, user: true, limited: false, own: true },
	"delete an MCP server": { admin: true, user: true, limited: false, own: true },
	"add an AI provider": { admin: true, user: true, limited: false, own: true },
	"start a chat": { admin: true, user: true, limited: false, own: true },
	"make a project": { admin: true, user: true, limited: false, own: true },
	"make a document": { admin: true, user: true, limited: false, own: true },
	"read a colleague's chat": { admin: true, user: true, limited: true, own: true },
	"write in a colleague's chat": { admin: true, user: true, limited: true, own: true },
	"rename a colleague's chat": { admin: true, user: true, limited: false, own: true },
	"archive a colleague's chat": { admin: true, user: true, limited: false, own: true },
	"delete a colleague's chat": { admin: true, user: true, limited: false, own: true },
	"give roles and invite": { admin: true, user: false, limited: false, own: true },
	"open the plugins page": { admin: false, user: false, limited: false, own: false },
};

const within = (promise, ms = 20_000) => {
	let timer;
	const late = new Promise((_, no) => (timer = setTimeout(() => no(new Error(`nothing within ${ms} ms`)), ms)));
	return Promise.race([promise, late]).finally(() => clearTimeout(timer));
};
const wait = (value, ok, ms) => within(v1.until(value, ok, ctx), ms);
const at = (c, workspace) => within(c.get(v1.Workspace, { workspace }, ctx));

/** A right the person doesn't have is a method that isn't there. */
class Missing extends Error {}
const call = (object, method, ...args) => {
	if (typeof object[method] !== "function") throw new Missing(method);
	return within(object[method](...args, ctx));
};

export const children = async (c, workspace) => (await wait((await at(c, workspace)).children, Boolean)).rows;
/** The things of a kind, once there is one: Pi Roam makes its own soon after its first start. */
export const things = async (c, workspace, kind) => {
	const list = await c.get(v1.ManagedThingsList, { workspace, kind, from: "" }, ctx);
	return (await wait(list.list, (l) => l?.rows.length > 0)).rows;
};
export const make = async (c, workspace, kind, name, input) => {
	const place = await at(c, workspace);
	return kind === PROJECT || kind === SessionWorkspace.name
		? (await call(place, "makeWorkspace", { kind, name, input })).workspace
		: (await call(place, "makeThing", { kind, name, input })).thing;
};

/** What `person` can really do in `workspace`, by trying it. `boss`, an admin, makes what they try it on. */
export async function rights(boss, person, workspace) {
	const [rules, mcp] = [InstructionsKind.name, McpServerKind.name];
	const RULES = { text: "x" };
	const SERVER = { transport: { kind: "stdio", command: "true", args: [] } };
	const drop = async (id, method = "removeThing", key = "thing") =>
		call(await at(boss, workspace), method, { [key]: id }).catch(() => {});
	const on = async (Kind, thing, method, args) => {
		const held = await within(person.get(Kind.contract, { workspace, thing }, ctx));
		return call(held, method, args);
	};
	// The one the place has, or for a project the one of its own.
	const setting = async (Kind) => {
		const row = (await things(boss, workspace, Kind.name)).find((t) => t.from === null);
		return row?.thing ?? make(boss, workspace, Kind.name, "tools", { disabled: [] });
	};
	const chat = async (use) => {
		const session = await make(boss, workspace, SessionWorkspace.name, "a colleague's", {});
		try {
			await use(session);
		} finally {
			await call(await at(boss, workspace), "archiveWorkspace", { workspace: session, archived: false }).catch(() => {});
			await drop(session, "removeWorkspace", "workspace");
		}
	};
	const added = async (kind, input) => drop(await make(person, workspace, kind, "mine", input));
	const given = async (kind, input, use) => {
		const thing = await make(boss, workspace, kind, "the team's", input);
		try {
			await use(thing);
		} finally {
			await drop(thing);
		}
	};
	const tries = {
		"change session defaults": async () =>
			on(SessionDefaultsKind, await setting(SessionDefaultsKind), "setFields", { shared: true }),
		"switch an agent tool": async () => {
			const tools = await setting(CodingToolsKind);
			await on(CodingToolsKind, tools, "switchTool", { tool: "bash", on: false });
			await on(CodingToolsKind, tools, "switchTool", { tool: "bash", on: true });
		},
		"add instructions": () => added(rules, RULES),
		"change instructions": () => given(rules, RULES, (t) => on(InstructionsKind, t, "set", { text: "y" })),
		"delete instructions": () =>
			given(rules, RULES, async (thing) => call(await at(person, workspace), "removeThing", { thing })),
		"add an MCP server": () => added(mcp, SERVER),
		"change an MCP server": () => given(mcp, SERVER, (t) => on(McpServerKind, t, "setAlias", { alias: "zz" })),
		"delete an MCP server": () =>
			given(mcp, SERVER, async (thing) => call(await at(person, workspace), "removeThing", { thing })),
		"add an AI provider": async () => {
			const place = await at(person, workspace);
			if (!(await wait(place.makes, (m) => m !== undefined, 2000).catch(() => []))?.includes("pi.providers.compatible"))
				throw new Missing("not offered");
		},
		"start a chat": async () =>
			drop(await make(person, workspace, SessionWorkspace.name, "mine", {}), "removeWorkspace", "workspace"),
		"make a project": async () =>
			drop(await make(person, workspace, PROJECT, "mine", { folder: "/tmp" }), "removeWorkspace", "workspace"),
		"make a document": () => added(DOCUMENT, {}),
		"read a colleague's chat": () =>
			chat(async (s) => {
				if (!(await at(person, s)).info.value.present) throw new Missing("not there");
			}),
		"write in a colleague's chat": () =>
			chat(async (s) => {
				const talk = await person.get(AgentConversation, { session: v1.sessionOf(s), conversation: "1" }, ctx);
				await wait(talk.view, (view) => view !== undefined);
				await call(v1.withTicks(talk, "send") ?? {}, "submit", { parts: ["hi"], whenBusy: "followUp", requestId: randomUUID() });
			}),
		"rename a colleague's chat": () => chat(async (s) => call(await at(person, s), "setName", { name: "zz" })),
		"archive a colleague's chat": () =>
			chat(async (s) => call(await at(person, workspace), "archiveWorkspace", { workspace: s, archived: true })),
		"delete a colleague's chat": () =>
			chat(async (s) => call(await at(person, workspace), "removeWorkspace", { workspace: s })),
		"give roles and invite": async () => call(await at(person, workspace), "invite", { role: "viewer" }),
		"open the plugins page": async () => {
			const { ControlPlugins } = await import("@earendil-works/pi-roam/v1/control");
			await wait((await within(person.get(ControlPlugins, {}, ctx), 3000)).supervised, (s) => s !== undefined, 3000);
		},
	};
	const found = {};
	for (const [what, attempt] of Object.entries(tries)) {
		try {
			await attempt();
			found[what] = true;
		} catch (error) {
			// Only a refusal is a no: anything else means this no longer tests what it says.
			if (!(error instanceof Missing) && !/forbidden|denied/i.test(`${error.code} ${error.message}`)) throw new Error(`${what}: ${error.stack}`);
			found[what] = false;
		}
	}
	return found;
}

/** The column of `TABLE` a person should have. */
export const column = (name) => Object.fromEntries(Object.entries(TABLE).map(([what, who]) => [what, who[name]]));

// In a running instance: BOSS and PERSON are Pi Roam sign-in tokens, COLUMN the column PERSON should have, PLACE the
// workspace, or the top. `docker exec -i -w /opt/pi-roam ... node --input-type=module -` finds the imports.
if (process.env.COLUMN) {
	const { createHost, webSocketLink } = await import("@earendil-works/chord");
	const { WebSocket } = await import("@earendil-works/pi-roam/v1/server");
	const connect = async (token) => {
		const host = "pi.agentruntime.internal";
		const socket = new WebSocket("ws://127.0.0.1:8799/chord", ["pi-roam", `pi.token.${token}`], {
			headers: { host, origin: `https://${host}` },
		});
		const client = createHost({ onError: () => {} });
		// Listening before "open", as the page does: Pi Roam's hello can arrive with it and would be lost.
		client.connect(webSocketLink(socket), { principal: { kind: "server" } }, ctx);
		await new Promise((resolve, reject) => socket.once("open", resolve).once("error", reject));
		await client.load([], ctx);
		return client;
	};
	const [boss, person] = [await connect(process.env.BOSS), await connect(process.env.PERSON)];
	const place = process.env.PLACE || (await at(boss, v1.PI_WORKSPACE)).info.value.workspace;
	const found = await rights(boss, person, place);
	const wrong = Object.entries(column(process.env.COLUMN)).filter(([what, may]) => found[what] !== may);
	for (const [what, may] of wrong) console.log(`${what}: should be ${may ? "possible" : "refused"}, but isn't`);
	process.exit(wrong.length === 0 ? 0 : 1);
}
