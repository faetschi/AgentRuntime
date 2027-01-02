// Limited rights on Pi Roam's own test server, with its real roles and store. It needs Pi Roam's package, see the README.

import assert from "node:assert/strict";
import { createHmac, randomUUID } from "node:crypto";
import { existsSync, mkdtempSync, writeFileSync } from "node:fs";
import http from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, test } from "node:test";
import { fileURLToPath } from "node:url";

let hasPiRoam = true;
try {
	import.meta.resolve("@earendil-works/pi-roam/v1/testing");
} catch {
	hasPiRoam = false;
}
// CI must notice when it is missing.
if (process.env.CI) hasPiRoam = true;
const real = { skip: !hasPiRoam && "Pi Roam is not installed" };

const KEY = "k".repeat(64);
const HOST = "127.0.0.1";
// Loaded only when they are there; the types of what comes from them say nothing to this file.
let v1: any, testing: any, signIn: any, table: any;
let t: any;
let people: any;
const clients: Record<string, any> = {};
const errors: string[] = [];

if (hasPiRoam) {
	before(async () => {
		const keyFile = join(mkdtempSync(join(tmpdir(), "bridge-key-")), "key");
		writeFileSync(keyFile, KEY);
		process.env.AGENTRUNTIME_BRIDGE_KEY_FILE = keyFile;
		process.env.AGENTRUNTIME_INSTANCE = "it";
		v1 = await import("@earendil-works/pi-roam/v1");
		testing = await import("@earendil-works/pi-roam/v1/testing");
		signIn = await import("@earendil-works/pi-roam/v1/server/sign-in");
		table = await import("./rights.mjs");
		const say = console.error;
		console.error = (...all: unknown[]) => {
			errors.push(all.map(String).join(" "));
			say(...all);
		};
		t = await testing.testServer({ plugins: [fileURLToPath(new URL("..", import.meta.url))] }, v1.BACKGROUND_CONTEXT);
		people = {};
	});
	after(() => t?.close(v1.BACKGROUND_CONTEXT));
}

function post(path: string, claims: object, token?: string): Promise<{ status: number; body: any }> {
	const all = { aud: "it", exp: Math.floor(Date.now() / 1000) + 60, jti: randomUUID(), ...claims };
	const body = Buffer.from(JSON.stringify(all)).toString("base64url");
	const note = `${body}.${createHmac("sha256", KEY).update(body).digest("base64url")}`;
	return new Promise((resolve, reject) => {
		const headers: Record<string, string> = { "content-type": "application/json", origin: `http://${HOST}:${t.port}` };
		if (token !== undefined) headers.authorization = `Bearer ${token}`;
		const asked = http.request({ host: HOST, port: t.port, path: `/_pi-roam/sign-in/agentruntime/${path}`, method: "POST", headers }, (res) => {
			let text = "";
			res.on("data", (more) => (text += more));
			res.on("end", () => resolve({ status: res.statusCode!, body: text.startsWith("{") ? JSON.parse(text) : text }));
		});
		asked.on("error", reject);
		asked.end(JSON.stringify({ note }));
	});
}

/** Signs `sub` in as edge does, and answers their client and where their page goes. */
async function login(sub: string, role = "member", project?: string) {
	const { status, body } = await post("", { act: "login", sub, name: sub, role, project });
	assert.equal(status, 200);
	assert.ok(body.token);
	const person = await t.host.root(
		async (ctx: any) => (await ctx.get(signIn.SignInFlow, {})).personOf({ provider: "agentruntime", subject: sub }, ctx),
		v1.BACKGROUND_CONTEXT,
	);
	const client = await t.client({ kind: "person", person, name: sub }, v1.BACKGROUND_CONTEXT);
	clients[sub] = client;
	return { client, open: body.open as string | undefined, person };
}
async function sync(members: string[], admins: string[], projects?: Record<string, string>) {
	const { status, body } = await post("sync", { act: "sync", members, admins, projects });
	assert.equal(status, 200);
	return body.limited;
}
const PROJECT = "pi.coding.project";
const top = async (c: any) => c.get(v1.Workspace, { workspace: v1.PI_WORKSPACE }, v1.BACKGROUND_CONTEXT);
const roleAt = async (c: any, workspace = "") => {
	const place = await c.get(v1.Workspace, { workspace }, v1.BACKGROUND_CONTEXT);
	await v1.until(place.info, () => true, v1.BACKGROUND_CONTEXT);
	const has = (tick: string) => v1.withTicks(place, tick) !== undefined;
	return has("share") ? "admin" : has("move") ? "editor" : has("request") ? "participant" : place.info.value.present ? "viewer" : "none";
};
const projects = async (c: any): Promise<{ name: string; workspace: string }[]> =>
	(await table.children(c, "")).filter((row: any) => row.kind === PROJECT);
const idIn = (open: string | undefined) => /^\/at\/w\/([^/?]+)\?app=/.exec(open ?? "")?.[1];

test("without the new field everything is as it was", real, async () => {
	await sync(["mia", "ben", "eva"], ["mia"]);
	const mia = await login("mia", "admin");
	const ben = await login("ben");
	assert.equal(ben.open, undefined);
	assert.equal(await roleAt(mia.client), "admin");
	assert.equal(await roleAt(ben.client), "editor");
	assert.deepEqual(await projects(mia.client), []);
	const id = (await top(mia.client)).info.value.workspace;
	assert.deepEqual(await table.rights(mia.client, mia.client, id), table.column("admin"));
	assert.deepEqual(await table.rights(mia.client, ben.client, id), table.column("user"));
});

const RULES = "pi.prompt.instructions";
const MCP = "pi.mcp.server";
const DOCUMENT = "pi.markdown-documents.document";
const CHAT = "pi.sessions.session";
const names = { ben: "Ben", eva: "Eva", zoe: "Zoe" };
/** What each made at the top while they could. */
const made: Record<string, Record<string, string>> = {};
const topId = async () => (await top(clients.mia)).info.value.workspace;
const mayChange = async (sub: string, thing: string) => {
	const { InstructionsKind } = await import("@earendil-works/pi-roam/v1/prompt" as string);
	const held = await clients[sub].get(InstructionsKind.contract, { workspace: await topId(), thing }, v1.BACKGROUND_CONTEXT);
	return typeof held.set === "function";
};
let bens = "";

test("limits switched on while people are connected", real, async () => {
	await sync(["mia", "ben", "eva"], ["mia", "eva"]);
	await login("eva", "admin");
	for (const sub of ["ben", "eva"]) {
		const place = await topId();
		const c = clients[sub];
		made[sub] = {
			rules: await table.make(c, place, RULES, `${sub}'s rules`, { text: "x" }),
			closed: await table.make(c, place, RULES, `${sub}'s other rules`, { text: "x" }),
			mcp: await table.make(c, place, MCP, `${sub}'s tools`, { transport: { kind: "stdio", command: "true", args: [] } }),
			document: await table.make(c, place, DOCUMENT, `${sub}'s note`, {}),
			chat: await table.make(c, place, CHAT, `${sub}'s chat`, {}),
			project: await table.make(c, place, PROJECT, `${sub}'s old project`, { folder: "/tmp" }),
		};
		assert.equal(await mayChange(sub, made[sub].rules), true);
	}
	// Eva also stops being an admin.
	assert.equal(await sync(["mia", "ben", "eva"], ["mia"], { ben: names.ben, eva: names.eva }), 2);
	assert.equal(await roleAt(clients.mia), "admin");
	for (const sub of ["ben", "eva"]) {
		const c = clients[sub];
		assert.equal(await roleAt(c), "participant");
		// The settings they made reach everyone, so they are no longer theirs. Everything they work in is.
		assert.equal(await mayChange(sub, made[sub].rules), false);
		assert.equal(await roleAt(c, made[sub].chat), "admin");
		assert.equal(await roleAt(c, made[sub].project), "admin");
		const own = (await projects(c)).find((row) => row.name === names[sub as "ben"])!;
		assert.equal(await roleAt(c, own.workspace), "admin");
	}
	const list = await clients.ben.get(v1.ManagedThingsList, { workspace: await topId(), kind: "", from: "" }, v1.BACKGROUND_CONTEXT);
	const rows = (await v1.until(list.list, (l: any) => l?.rows.length > 0, v1.BACKGROUND_CONTEXT)).rows;
	const ticks = (thing: string) => rows.find((row: any) => row.thing === thing)?.ticks ?? [];
	assert.ok(ticks(made.ben!.document!).includes("write"), "his document");
	assert.ok(!ticks(made.ben!.mcp!).includes("edit"), "his MCP server");
	assert.deepEqual(errors, []);
});

test("what people with limited rights may do", real, async () => {
	const place = await topId();
	bens = (await projects(clients.ben)).find((row) => row.name === "Ben")!.workspace;
	assert.deepEqual(await table.rights(clients.mia, clients.ben, place), table.column("limited"));
	assert.deepEqual(await table.rights(clients.mia, clients.ben, bens), table.column("own"));
	assert.deepEqual(await table.rights(clients.mia, clients.mia, place), table.column("admin"));
	// A colleague's project is open to them as their chats are.
	assert.equal(await roleAt(clients.eva, bens), "participant");
});

test("signing in leads to their own project, also the first time", real, async () => {
	assert.equal(idIn((await login("ben", "member", "Ben")).open), bens);
	assert.equal((await login("mia", "admin")).open, undefined);
	const zoe = await login("zoe", "member", "Zoe");
	assert.equal(await roleAt(zoe.client), "participant");
	assert.equal(await roleAt(zoe.client, idIn(zoe.open)), "admin");
	assert.equal((await projects(zoe.client)).find((row) => row.workspace === idIn(zoe.open))?.name, "Zoe");
});

test("a project follows its person's name, until someone renames it", real, async () => {
	const nameNow = async () => (await projects(clients.mia)).find((row) => row.workspace === bens)?.name;
	const all = ["mia", "ben", "eva", "zoe"];
	await sync(all, ["mia"], { ...names, ben: "Benjamin" });
	assert.equal(await nameNow(), "Benjamin");
	const place = await clients.ben.get(v1.Workspace, { workspace: bens }, v1.BACKGROUND_CONTEXT);
	await place.setName({ name: "My corner" }, v1.BACKGROUND_CONTEXT);
	await sync(all, ["mia"], { ...names, ben: "Benny" });
	assert.equal(await nameNow(), "My corner");
});

test("a person's name follows a rename, until they choose one themselves", real, async () => {
	const open = async (name: string, token?: string) => {
		const { status, body } = await post("", { act: "login", sub: "ada", name, role: "member" }, token);
		assert.equal(status, 200);
		return body.token as string | undefined;
	};
	await sync(["mia", "ben", "eva", "zoe", "ada"], ["mia"], names);
	const token = await open("Ada");
	const { person } = await login("ada");
	const me = await (await t.client({ kind: "person", person, name: "Ada" }, v1.BACKGROUND_CONTEXT)).get(v1.Person, { person }, v1.BACKGROUND_CONTEXT);
	await v1.until(me.info, (info: any) => info.name === "Ada", v1.BACKGROUND_CONTEXT);
	const becomes = async (name: string) => {
		for (let n = 0; n < 100 && me.info.value.name !== name; n++) await new Promise((r) => setTimeout(r, 50));
		assert.equal(me.info.value.name, name);
	};
	assert.equal(await open("Ada Berg", token), undefined, "the browser keeps its sign-in");
	await becomes("Ada Berg");
	await open("Ada Roth", token);
	await becomes("Ada Roth");
	await v1.withTicks(me, "rename").renamePerson({ name: "Addy" }, v1.BACKGROUND_CONTEXT);
	await becomes("Addy");
	await open("Ada Roth", token);
	await open("Ada Sand", token);
	await new Promise((r) => setTimeout(r, 300));
	assert.equal(me.info.value.name, "Addy");
	assert.deepEqual(errors, []);
});

test("a restart keeps whose project is whose, an archived one comes back, a deleted one is replaced", real, async () => {
	const all = ["mia", "ben", "eva", "zoe"];
	t = await t.restart(v1.BACKGROUND_CONTEXT);
	await sync(all, ["mia"], names);
	await login("mia", "admin");
	assert.equal(idIn((await login("ben", "member", "Ben")).open), bens);
	const place = await top(clients.mia);
	await place.archiveWorkspace({ workspace: bens, archived: true }, v1.BACKGROUND_CONTEXT);
	assert.equal((await projects(clients.ben)).some((row) => row.workspace === bens), false);
	assert.equal(idIn((await login("ben", "member", "Ben")).open), bens);
	assert.equal(await roleAt(clients.ben, bens), "admin");
	await place.removeWorkspace({ workspace: bens }, v1.BACKGROUND_CONTEXT);
	const next = idIn((await login("ben", "member", "Ben")).open)!;
	assert.notEqual(next, bens);
	assert.equal(await roleAt(clients.ben, next), "admin");
	bens = next;
});

test("a removed person's project waits for them, and never becomes that of someone else with their name", real, async () => {
	await sync(["mia", "eva", "zoe", "ben-2"], ["mia"], { ...names, "ben-2": "Ben" });
	const other = await login("ben-2", "member", "Ben");
	assert.ok(idIn(other.open));
	assert.notEqual(idIn(other.open), bens);
	assert.equal(await roleAt(other.client, bens), "participant");
	await sync(["mia", "ben", "eva", "zoe", "ben-2"], ["mia"], { ...names, "ben-2": "Ben (ben2)" });
	assert.equal(idIn((await login("ben", "member", "Ben")).open), bens);
	assert.equal(await roleAt(clients.ben, bens), "admin");
	assert.ok(existsSync(join(t.home, "people", "Ben")) && existsSync(join(t.home, "people", "Ben-3")), "folders of their own");
});

test("a role change applies at once, and switching off gives everyone their rights back", real, async () => {
	const all = ["mia", "ben", "eva", "zoe"];
	const place = await topId();
	const share = await top(clients.mia);
	const { person } = await login("ben", "member", "Ben");
	// Their role on a setting they made: only an Admin of it may share it.
	const adminOf = async (sub: string, thing: string) => {
		const list = await clients[sub].get(v1.ShareList, { workspace: place, thing }, v1.BACKGROUND_CONTEXT);
		const { rows } = await v1.until(list.list, (l: any) => l !== undefined, v1.BACKGROUND_CONTEXT);
		return rows.find((row: any) => row.party.person === people[sub])?.role === "admin";
	};
	people.ben = person;
	people.eva = (await login("eva", "member", "Eva")).person;
	// Meanwhile an admin decided on two of them, and another is gone.
	await share.setRole({ party: { kind: "person", person }, role: "viewer", thing: made.ben!.mcp! }, v1.BACKGROUND_CONTEXT);
	await share.setRole({ party: { kind: "person", person }, role: "none", thing: made.ben!.closed! }, v1.BACKGROUND_CONTEXT);
	await share.removeThing({ thing: made.eva!.mcp! }, v1.BACKGROUND_CONTEXT);
	assert.equal(await adminOf("ben", made.ben!.rules!), false);
	const eva = (await login("eva", "member", "Eva")).client;
	assert.equal(await roleAt(eva), "participant");
	await sync(all, ["mia", "eva"], { ben: "Ben", zoe: "Zoe" });
	assert.equal(await roleAt(eva), "admin");
	await sync(all, ["mia"]);
	assert.equal(await roleAt(eva), "editor");
	assert.equal(await roleAt(clients.ben), "editor");
	assert.equal(await roleAt(clients.ben, bens), "admin");
	assert.equal(await mayChange("ben", made.ben!.rules!), true);
	assert.equal(await adminOf("ben", made.ben!.rules!), true);
	assert.equal(await adminOf("eva", made.eva!.rules!), true);
	assert.equal(await adminOf("ben", made.ben!.mcp!), false);
	const rows = await table.things(clients.ben, place, RULES);
	assert.equal(rows.find((row: any) => row.thing === made.ben!.closed).letIn, false);
	// On and off again: what was given back is taken again.
	await sync(all, ["mia"], names);
	assert.equal(await mayChange("ben", made.ben!.rules!), false);
	await sync(all, ["mia"]);
	assert.equal(await adminOf("ben", made.ben!.rules!), true);
	assert.equal((await login("ben")).open, undefined);
	assert.deepEqual(await table.rights(clients.mia, clients.ben, await topId()), table.column("user"));
	assert.deepEqual(errors, []);
});

test("without a project they get in with a normal user's rights, and the log says so", real, async () => {
	const { rmSync } = await import("node:fs");
	rmSync(join(t.home, "people"), { recursive: true, force: true });
	writeFileSync(join(t.home, "people"), "in the way");
	const say = console.error;
	const said: string[] = [];
	console.error = (...all: unknown[]) => void said.push(all.map(String).join(" "));
	try {
		const max = await login("max", "member", "Max");
		assert.equal(max.open, undefined);
		assert.equal(await roleAt(max.client), "editor");
	} finally {
		console.error = say;
	}
	assert.match(said.join("\n"), /no project for max, whose rights are therefore not limited/);
	// It works again by itself.
	rmSync(join(t.home, "people"));
	await sync(["max", "mia"], ["mia"], { max: "Max" });
	assert.equal(await roleAt(clients.max), "participant");
});
