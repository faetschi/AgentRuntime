// Many people against the stack test/linux/setup.sh leaves running. Runs in a container of the instance image on the
// server (load.sh). Each person logs in and opens through caddy and edge and keeps a real Pi Roam connection.
//   node load.mjs A B C K      RUNS=3 repeats A and C
import { execFile } from "node:child_process";
import { readFileSync, writeFileSync } from "node:fs";
import https from "node:https";

const modules = "/opt/pi-roam/node_modules";
const pi = `${modules}/@earendil-works/pi-roam`;
const v1 = await import(`${pi}/dist/src/api/v1/index.js`);
export const sessions = await import(`${pi}/dist/plugins/sessions/contract.js`);
const providers = await import(`${pi}/dist/plugins/providers/contract.js`);
const catalog = await import(`${modules}/@earendil-works/pi-ai/dist/providers/opencode.models.js`);
const chord = await import(`${modules}/@earendil-works/chord/dist/index.js`);
const { WebSocket } = await import(`${modules}/ws/wrapper.mjs`);
export const ctx = v1.BACKGROUND_CONTEXT;

export const DOMAIN = "agentruntime.localhost";
export const PASSWORD = "correct horse battery";
const RUNS = Number(process.env.RUNS ?? 1);
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
export const now = () => performance.now();
export const ms = (t) => Math.round(now() - t);
export const range = (n) => [...Array(n).keys()];

export const results = { errors: [], dropped: 0, scenarios: [] };
export const fail = (what, error) => {
	const message = `${what}: ${error?.message ?? error}`.slice(0, 200);
	results.errors.push(message);
	console.log("ERROR", message);
};
export function summary(values) {
	const s = [...values].sort((a, b) => a - b);
	return s.length ? { n: s.length, median: s[Math.floor(s.length / 2)], p95: s[Math.floor(s.length * 0.95)], max: s.at(-1) } : { n: 0 };
}
const report = (name, data) => {
	results.scenarios.push({ name, ...data });
	console.log(name, JSON.stringify(data));
	writeFileSync("/out/results.json", JSON.stringify(results, null, 1));
};

// ---- the server: admin commands and resource samples

export const docker = (args, input) =>
	new Promise((resolve, reject) => {
		const child = execFile("docker", args, { maxBuffer: 1 << 24 }, (error, out, err) => (error ? reject(new Error(err || error.message)) : resolve(out.trim())));
		child.stdin.end(input ?? "");
	});
export const admin = (args, input) => docker(["exec", "-i", "agentruntime-edge", "agentruntime", ...args], input);

// The server's own memory, without reclaimable file cache (cgroup v1 or v2 of its first process).
export function serverMemory() {
	const root = "/proc/1/root/sys/fs/cgroup";
	const stat = (file, key) => Number(readFileSync(file, "utf8").match(new RegExp(`^${key} (\\d+)`, "m"))?.[1] ?? 0);
	try {
		return Number(readFileSync(`${root}/memory/memory.usage_in_bytes`, "utf8")) - stat(`${root}/memory/memory.stat`, "total_inactive_file");
	} catch {
		return Number(readFileSync(`${root}/memory.current`, "utf8")) - stat(`${root}/memory.stat`, "inactive_file");
	}
}

const units = { B: 1, KiB: 2 ** 10, MiB: 2 ** 20, GiB: 2 ** 30 };
export const MiB = (bytes) => Math.round(bytes / 2 ** 20);
let phase = "";
export const samples = {};
export async function sample() {
	for (;;) {
		const label = phase;
		if (label) {
			try {
				const out = await docker(["stats", "--no-stream", "--format", "{{.Name}};{{.MemUsage}};{{.CPUPerc}}"]);
				const containers = out.split("\n").map((line) => {
					const [name, mem, cpu] = line.split(";");
					const [, value, unit] = mem.match(/^([\d.]+)(\w+)/);
					return { name, mem: Number(value) * units[unit], cpu: parseFloat(cpu) };
				});
				if (label === phase) (samples[label] ??= []).push({ server: serverMemory(), containers });
			} catch (error) {
				console.log("sample failed:", error.message);
			}
		}
		await sleep(2000);
	}
}

// Per phase: memory is the highest seen, CPU the average, instances are per instance.
export function usage(label) {
	const all = samples[label] ?? [];
	const out = { samples: all.length, serverMiB: MiB(Math.max(0, ...all.map((s) => s.server))) };
	for (const [key, match] of [["edge", /-edge$/], ["egress", /-egress$/], ["manager", /-manager$/], ["caddy", /-caddy$/], ["driver", /^ar-load$/], ["instance", /^ar-i-/]]) {
		const found = all.flatMap((s) => s.containers.filter((c) => match.test(c.name)));
		if (!found.length) continue;
		const avg = (f) => found.reduce((sum, c) => sum + f(c), 0) / found.length;
		out[key] = { MiB: MiB(key === "instance" ? avg((c) => c.mem) : Math.max(...found.map((c) => c.mem))), cpu: Math.round(avg((c) => c.cpu)) };
		if (key === "instance") out[key].maxMiB = MiB(Math.max(...found.map((c) => c.mem)));
	}
	return out;
}
export async function measure(label, seconds, work) {
	phase = label;
	const done = work ? await work() : undefined;
	await sleep(seconds * 1000);
	phase = "";
	return done;
}

// ---- people

export class Person {
	constructor(name) {
		this.name = name;
		this.cookies = {};
		this.tokens = {};
		this.live = {};
		this.agent = new https.Agent({ keepAlive: true, rejectUnauthorized: false });
	}

	request(method, host, path, headers = {}, body = "") {
		return new Promise((resolve, reject) => {
			const req = https.request(
				{ host: "127.0.0.1", port: 443, method, path, servername: host, agent: this.agent, timeout: 180_000, headers: { host, accept: "text/html", cookie: this.cookies[host] ?? "", "content-length": Buffer.byteLength(body), ...headers } },
				(res) => {
					let text = "";
					res.on("data", (d) => (text += d));
					res.on("end", () => {
						const set = res.headers["set-cookie"]?.map((c) => c.split(";")[0]);
						if (set) this.cookies[host] = set.join("; ");
						resolve({ status: res.statusCode, headers: res.headers, text });
					});
				},
			);
			req.on("timeout", () => req.destroy(new Error("timeout")));
			req.on("error", reject);
			req.end(body);
		});
	}

	form(path, body = "", host = DOMAIN) {
		return this.request("POST", host, path, { origin: `https://${DOMAIN}`, "content-type": "application/x-www-form-urlencoded" }, body);
	}

	async login() {
		const res = await this.form("/login", new URLSearchParams({ name: this.name, password: PASSWORD }).toString());
		if (res.status !== 303) throw new Error(`login ${this.name}: ${res.status}`);
	}

	// From the portal's button to a signed-in Pi Roam connection.
	async open(id) {
		const host = `${id}.${DOMAIN}`;
		let page = await this.form(`/open/${id}`);
		// A start that takes longer shows a page that reloads itself until the instance is ready.
		for (const until = now() + 180_000; page.text.includes('http-equiv="refresh"') && now() < until; ) {
			await sleep(2000);
			page = await this.request("GET", DOMAIN, `/open/${id}`);
		}
		const form = page.text.match(/name="t" value="([A-Z0-9]+)"/);
		if (!form) throw new Error(`open ${id}: ${page.status} ${page.text.match(/<h1>(.*?)<\/h1>/)?.[1]}`);
		const entered = await this.form("/_agentruntime/enter", `t=${form[1]}`, host);
		const note = entered.headers.location?.split("#")[1];
		if (!note) throw new Error(`enter ${id}: ${entered.status}`);
		const bridged = await this.request("POST", host, "/_pi-roam/sign-in/agentruntime/", { origin: `https://${host}`, "content-type": "application/json" }, JSON.stringify({ note }));
		if (bridged.status !== 200) throw new Error(`bridge ${id}: ${bridged.status}`);
		this.tokens[id] = JSON.parse(bridged.text).token ?? this.tokens[id];
		await this.connect(id);
	}

	async connect(id) {
		this.leave(id);
		const host = `${id}.${DOMAIN}`;
		const socket = new WebSocket("wss://127.0.0.1:443/chord", ["pi-roam", `pi.token.${this.tokens[id]}`], {
			servername: host, rejectUnauthorized: false, handshakeTimeout: 60_000,
			headers: { host, origin: `https://${host}`, cookie: this.cookies[host] },
		});
		const live = { socket, expected: false };
		await new Promise((resolve, reject) => socket.once("open", resolve).once("error", reject));
		socket.on("error", () => {});
		live.closed = new Promise((resolve) =>
			socket.once("close", (code) => {
				live.gone = true;
				if (!live.expected) {
					results.dropped++;
					console.log("dropped", this.name, id, code);
				}
				resolve(now());
			}),
		);
		live.client = chord.createHost({ onError: () => {} });
		live.client.connect(chord.webSocketLink(socket), { principal: { kind: "server" } }, ctx);
		await within(60, "workspace", async () => {
			await live.client.load([], ctx);
			live.root = await live.client.get(v1.Workspace, { workspace: v1.PI_WORKSPACE }, ctx);
			await v1.until(live.root.info, (info) => info.present, ctx);
		});
		this.live[id] = live;
	}

	leave(id) {
		const live = this.live[id];
		if (!live) return;
		live.expected = true;
		live.socket.close();
		delete this.live[id];
	}

	// One agent turn: the fake AI runs a command of TASK_SECONDS and the answer quotes it.
	async task(id) {
		const live = this.live[id];
		const mark = `TASK-${this.name}-${++taskCount}`;
		await within(150, mark, async () => {
			if (!live.talk) {
				const offered = await live.client.get(providers.SessionModels, { workspace: live.root.info.value.workspace, agents: "new" }, ctx);
				const [provider] = await v1.until(offered.providers, (ids) => ids.length > 0, ctx);
				const model = Object.values(catalog.OPENCODE_MODELS).find((m) => m.api === "openai-completions").id;
				const { workspace } = await v1.withTicks(live.root, "make").makeWorkspace({ kind: sessions.SessionWorkspace.name, name: mark, input: { model: { provider, model, thinking: "off" } } }, ctx);
				this.session = v1.sessionOf(workspace);
				live.talk = await live.client.get(sessions.AgentConversation, { session: this.session, conversation: "1" }, ctx);
			}
			await v1.withTicks(live.talk, "send").submit({ parts: [`Run ${mark}`], whenBusy: "followUp", requestId: mark }, ctx);
			await answered(live.talk, mark);
		});
	}
}
let taskCount = 0;

export const answered = (talk, mark) =>
	v1.until(
		talk.view,
		(view) => {
			const failure = view?.docs["pi.live"]?.runFailure;
			if (failure) throw new Error(`run failed: ${JSON.stringify(failure)}`);
			return !view?.docs["pi.live"]?.run && JSON.stringify((view?.entries ?? []).flatMap((e) => e.model ?? []).filter((m) => m.role === "assistant")).includes(`done-${mark}`);
		},
		ctx,
	);

export function within(seconds, what, work) {
	let timer;
	return Promise.race([work(), new Promise((_, reject) => (timer = setTimeout(() => reject(new Error(`${what} not within ${seconds} s`)), seconds * 1000)))]).finally(() => clearTimeout(timer));
}

export async function timed(list, what, work) {
	const start = now();
	try {
		await work();
		list.push(ms(start));
		return true;
	} catch (error) {
		fail(what, error);
		return false;
	}
}

const users = new Set((await admin(["user", "list"])).split("\n").slice(1).map((l) => l.split(/\s+/)[0]));
export async function people(n) {
	const list = range(n).map((i) => new Person(`p${i + 1}`));
	for (const p of list) if (!users.has(p.name)) (await admin(["user", "add", p.name], `${PASSWORD}\n`), users.add(p.name));
	return list;
}
const instances = new Set((await admin(["instance", "list"])).split("\n").slice(1).map((l) => l.split(/\s+/)[0]));
export async function instance(id) {
	if (!instances.has(id)) (await admin(["instance", "create", id]), instances.add(id));
}
export const stopAll = async () => {
	for (const id of instances) {
		await admin(["instance", "keep-running", id, "off"]);
		await admin(["instance", "stop", id]);
	}
};

// Time from asking for a removal until the person's connection is closed.
async function removal(person, id, delays, commands) {
	const live = person.live[id];
	live.expected = true;
	const start = now();
	try {
		await admin(["member", "remove", id, person.name, "--no-restart"]); // or the restart drops everyone and their tasks
		commands.push(ms(start));
		const closedAt = await within(30, "removal", () => live.closed);
		delays.push(Math.round(closedAt - start));
	} catch (error) {
		fail(`remove ${person.name} from ${id}`, error);
	}
	delete person.live[id];
}

// Portal page loads, one after another, until stop() is called.
export function portal(person) {
	const times = [];
	let going = true;
	const done = (async () => {
		while (going) {
			await timed(times, "portal", async () => {
				const res = await person.request("GET", DOMAIN, "/");
				if (res.status !== 200 || !res.text.includes("<ul>")) throw new Error(`portal ${res.status}`);
			});
			await sleep(500);
		}
	})();
	return async () => ((going = false), await done, summary(times));
}

// ---- scenarios

async function scenarioA(run) {
	for (const n of [5, 10, 25]) {
		const id = "shared";
		const label = `A run${run} ${n} people`;
		await stopAll();
		await instance(id);
		const group = await people(n);
		for (const p of group) await admin(["member", "add", id, p.name]);
		for (const p of group) await p.login();
		const errorsBefore = results.errors.length, droppedBefore = results.dropped;

		const cold = [], warm = [];
		await timed(cold, "cold open", () => group[0].open(id));
		await Promise.all(group.slice(1).map((p) => timed(warm, "open running", () => p.open(id))));
		await measure(`${label} idle`, 25);

		const running = Math.ceil(n / 2.5); // 2, 4, 10
		const tasks = [], delays = [], commands = [];
		let stop;
		await measure(`${label} tasks`, 0, async () => {
			stop = portal(group[0]);
			const work = group.slice(0, running).map((p) => timed(tasks, "task", () => p.task(id)));
			await sleep(5000);
			for (const p of group.slice(-3).filter((p) => p.live[id])) await removal(p, id, delays, commands);
			await Promise.all(work);
		});
		report(label, {
			openStoppedMs: cold[0], openRunningMs: summary(warm), portalMs: await stop(), running, taskMs: summary(tasks), removalMs: summary(delays), removeCommandMs: summary(commands),
			errors: results.errors.length - errorsBefore, dropped: results.dropped - droppedBefore, idle: usage(`${label} idle`), tasks: usage(`${label} tasks`),
		});
		group.forEach((p) => p.leave(id));
		for (const p of group) await admin(["member", "remove", id, p.name]).catch(() => {});
	}
}

async function scenarioB() {
	let memory = 0;
	for (const count of [10, 20]) {
		const label = `B ${count} instances`;
		// Stop before the server is short of memory: its limit is 20 GB.
		if (memory * 2 > 17 * 2 ** 30) return report(label, { skipped: `10 instances used ${MiB(memory)} MiB` });
		await stopAll();
		const groups = [];
		const all = await people(count * 3);
		let next = 0;
		for (const i of range(count)) {
			const id = `team${i + 1}`;
			await instance(id);
			const members = all.slice(next, (next += (i % 5) + 1));
			for (const p of members) await admin(["member", "add", id, p.name]);
			groups.push({ id, members });
		}
		for (const p of all.slice(0, next)) await p.login();
		const errorsBefore = results.errors.length, droppedBefore = results.dropped;

		const first = [], others = [], tasks = [], rejoin = [], delays = [], commands = [];
		let stop;
		const started = now();
		await measure(`${label} opening`, 0, async () => {
			stop = portal(groups[0].members[0]);
			await Promise.all(
				groups.map(async ({ id, members }, i) => {
					await sleep((i * 60_000) / count);
					await timed(first, `open stopped ${id}`, () => members[0].open(id));
					await Promise.all(members.slice(1).map((p) => timed(others, `open ${id}`, () => p.open(id))));
				}),
			);
		});
		const openedAll = Math.round(ms(started) / 1000);
		const openingPortal = await stop();
		await measure(`${label} idle`, 30);

		const seats = groups.flatMap(({ id, members }) => members.map((p) => ({ id, p, busy: false })));
		await measure(`${label} mixed`, 0, async () => {
			stop = portal(groups[0].members[0]);
			const pending = [];
			const end = now() + 180_000;
			while (now() < end) {
				const free = seats.filter((s) => !s.busy);
				const seat = free[Math.floor(Math.random() * free.length)];
				const action = Math.random();
				if (seat) {
					const { id, p } = seat;
					seat.busy = true;
					let work;
					if (!p.live[id]) work = timed(rejoin, "join", () => p.open(id));
					else if (action < 0.65) work = timed(tasks, "task", () => p.task(id));
					else if (action < 0.85) work = Promise.resolve(p.leave(id));
					// Removed, and later added again: the next turn of this seat opens anew.
					else work = removal(p, id, delays, commands).then(() => admin(["member", "add", id, p.name]));
					pending.push(work.finally(() => (seat.busy = false)));
				}
				await sleep(count === 10 ? 1500 : 750);
			}
			await Promise.all(pending);
		});
		memory = Math.max(...(samples[`${label} mixed`] ?? []).map((s) => s.server), ...(samples[`${label} idle`] ?? []).map((s) => s.server));
		report(label, {
			people: next, allOpenAfterS: openedAll, openStoppedMs: summary(first), openRunningMs: summary(others), portalWhileOpeningMs: openingPortal, portalMs: await stop(),
			taskMs: summary(tasks), rejoinMs: summary(rejoin), removalMs: summary(delays), removeCommandMs: summary(commands),
			errors: results.errors.length - errorsBefore, dropped: results.dropped - droppedBefore,
			opening: usage(`${label} opening`), idle: usage(`${label} idle`), mixed: usage(`${label} mixed`),
		});
		for (const { id, members } of groups) for (const p of members) p.leave(id);
		if (count === 20) {
			// the 21st instance, over the default limit
			await instance("extra");
			const [p] = await people(1);
			await admin(["member", "add", "extra", p.name]);
			await p.login();
			const answer = await p.open("extra").then(() => "opened", (e) => e.message);
			report("B over the limit", { answer });
		}
	}
}

async function scenarioC(run) {
	await instance("shared");
	const group = await people(50);
	for (const [label, window] of [["within 10 s", 10_000], ["all at once", 0]]) {
		const times = [], pages = [];
		const errorsBefore = results.errors.length;
		const start = now();
		await measure(`C run${run} ${label}`, 0, () =>
			Promise.all(
				group.map(async (p, i) => {
					await sleep((i * window) / group.length);
					p.cookies = {};
					if (await timed(times, "login", () => p.login())) await timed(pages, "first page", () => p.request("GET", DOMAIN, "/"));
				}),
			),
		);
		report(`C run${run} ${label}`, { allDoneMs: ms(start), loginMs: summary(times), portalMs: summary(pages), errors: results.errors.length - errorsBefore, usage: usage(`C run${run} ${label}`) });
	}
}

// kill -9 edge while people are connected and a task runs.
async function scenarioK() {
	const id = "shared";
	await stopAll();
	await instance(id);
	const group = await people(10);
	for (const p of group) await admin(["member", "add", id, p.name]);
	for (const p of group) await p.login();
	for (const p of group) await p.open(id);
	group[0].task(id).catch(() => {}); // its connection goes with edge
	await sleep(3000);
	const lives = group.map((p) => p.live[id]);
	lives.forEach((l) => (l.expected = true));
	const pid = Number(await docker(["inspect", "-f", "{{.State.Pid}}", "agentruntime-edge"]));
	const start = now();
	process.kill(pid, "SIGKILL");
	await Promise.all(lives.map((l) => within(30, "close", () => l.closed)));
	const closedMs = ms(start);
	const back = [];
	await Promise.all(
		group.map(async (p) => {
			// What a browser does: reconnect with the cookie and token it has.
			for (;;) {
				try {
					await p.connect(id);
					break;
				} catch (error) {
					if (ms(start) > 120_000) return fail(`reconnect ${p.name}`, error);
					await sleep(500);
				}
			}
			back.push(ms(start));
		}),
	);
	// The turn that was running: does its answer arrive in the same session?
	const mark = `TASK-${group[0].name}-${taskCount}`;
	const survived = await within(60, mark, async () => answered(await group[0].live[id].client.get(sessions.AgentConversation, { session: group[0].session, conversation: "1" }, ctx), mark)).then(() => true, () => false);
	const after = [];
	await timed(after, "task after edge kill", () => group[0].task(id));
	const fresh = new Person("p1");
	await timed(after, "login after edge kill", () => fresh.login());
	report("K kill -9 edge", { people: group.length, allClosedMs: closedMs, reconnectedMs: summary(back), taskRunningDuringKillFinished: survived, taskAndLoginAfter: after.length === 2 });
	group.forEach((p) => p.leave(id));
}

// Other scripts import the people and helpers above; the scenarios run only when this file is started.
if (process.argv[1]?.endsWith("/load.mjs")) {
	void sample();
	await measure("baseline", 15, stopAll);
	report("baseline, nothing running", { usage: usage("baseline") });
	for (const name of process.argv.slice(2)) {
		if (name === "A") for (const run of range(RUNS)) await scenarioA(run + 1);
		if (name === "B") await scenarioB();
		if (name === "C") for (const run of range(RUNS)) await scenarioC(run + 1);
		if (name === "K") await scenarioK();
	}
	await stopAll();
	console.log("errors", results.errors.length, "dropped", results.dropped);
	process.exit(results.errors.length || results.dropped ? 1 : 0);
}
