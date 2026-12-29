// 30 people with one personal instance each, arriving within ten minutes and working in waves.
// Needs AGENTRUNTIME_MAX_RUNNING=15 and a short AGENTRUNTIME_IDLE_TIMEOUT in .env.
//   sh /src/test/load/node.sh personal.mjs [people] [arrive-seconds] [total-seconds] [share who leave the tab open]
import { PASSWORD, Person, admin, docker, results, sleep, summary, within } from "./load.mjs";

const [N = 30, ARRIVE = 600, TOTAL = 1200, KEEP = 0.3] = process.argv.slice(2).map(Number);
const t0 = Date.now();
const secs = () => Math.round((Date.now() - t0) / 1000);
const log = (...a) => console.log(String(secs()).padStart(5), ...a);
const between = (a, b) => a + Math.random() * (b - a);
const stats = { opens: [], waits: [], refused: {}, tasks: [], taskErrors: {}, stoppedUnderThem: 0, waitingAtTheEnd: [], gotIn: new Set() };
const count = (o, k) => (o[k] = (o[k] ?? 0) + 1);
const end = () => secs() >= TOTAL;

const people = [];
for (let i = 1; i <= N; i++) {
	const id = `pp${i}`;
	const p = new Person(`pp${i}`);
	await admin(["user", "add", p.name], `${PASSWORD}\n`).catch(() => {});
	await admin(["instance", "create", id]).catch(() => {});
	await admin(["member", "add", id, p.name, "--admin"]);
	await admin(["instance", "keep-running", id, "off"]);
	await admin(["instance", "stop", id]);
	people.push({ p, id });
}
log("set up", N);

async function life({ p, id }, i) {
	await sleep((i * ARRIVE * 1000) / N);
	await p.login();
	while (!end()) {
		// Until they are in, they click Open again every 30 s.
		const asked = Date.now();
		let refused = 0;
		for (;;) {
			const started = Date.now();
			try {
				await within(200, "open", () => p.open(id));
				stats.opens.push(Date.now() - started);
				stats.gotIn.add(p.name);
				break;
			} catch (e) {
				refused++;
				count(stats.refused, String(e.message).replace(/pp\d+/g, "X").slice(0, 80));
				if (end()) return void stats.waitingAtTheEnd.push(p.name);
				await sleep(30_000);
			}
		}
		if (refused) (stats.waits.push(Math.round((Date.now() - asked) / 1000)), log(p.name, "got in after", Math.round((Date.now() - asked) / 1000), "s,", refused, "refusals"));
		// One wave of work.
		for (let n = 1 + Math.floor(Math.random() * 3); n > 0 && !end(); n--) {
			const started = Date.now();
			try {
				await p.task(id);
				stats.tasks.push(Date.now() - started);
			} catch (e) {
				count(stats.taskErrors, String(e.message).replace(/TASK-\S+/g, "TASK").slice(0, 100));
			}
			await sleep(between(5_000, 30_000));
		}
		// A pause: most close the tab, some leave it open.
		if (Math.random() < KEEP) {
			await sleep(between(60_000, 240_000));
			if (p.live[id]?.gone) stats.stoppedUnderThem++;
			p.leave(id);
		} else {
			p.leave(id);
			await sleep(between(60_000, 240_000));
		}
	}
	p.leave(id);
}

const running = async () => (await docker(["ps", "--format", "{{.Names}}", "--filter", "name=^ar-i-pp"])).split("\n").filter(Boolean).length;
const memory = async () => {
	const out = await docker(["stats", "--no-stream", "--format", "{{.Name}};{{.MemUsage}}"]);
	const units = { KiB: 1 / 1024, MiB: 1, GiB: 1024, B: 1 / 1048576 };
	return Math.round(out.split("\n").reduce((sum, l) => {
		const m = l.match(/;([\d.]+)(\w+)/);
		return m ? sum + Number(m[1]) * units[m[2]] : sum;
	}, 0));
};
let peak = 0;
const watch = (async () => {
	while (!end()) {
		const n = await running();
		peak = Math.max(peak, n);
		log(`running=${n} connected=${people.filter(({ p, id }) => p.live[id] && !p.live[id].gone).length} containersMiB=${await memory()}`);
		await sleep(30_000);
	}
})();
await Promise.all([watch, ...people.map(life)]);
log("everyone has gone; does it empty by itself?");
for (let i = 0; i < 12 && (await running()); i++) await sleep(15_000);
log("running at the end:", await running());
const edgeLog = await new Promise((resolve) => import("node:child_process").then(({ execFile }) =>
	execFile("docker", ["logs", "--since", new Date(t0).toISOString(), "agentruntime-edge"], { maxBuffer: 1 << 26 }, (e, o, err) => resolve(o + err))));
console.log(JSON.stringify({
	people: N, gotInAtLeastOnce: stats.gotIn.size, peakRunning: peak, opens: summary(stats.opens), refused: stats.refused, waitedSeconds: summary(stats.waits), waitingAtTheEnd: stats.waitingAtTheEnd,
	tasks: summary(stats.tasks), taskErrors: stats.taskErrors, tabStoppedUnderThem: stats.stoppedUnderThem, idleStops: (edgeLog.match(/stopped: idle/g) ?? []).length,
	dropped: results.dropped,
}, null, 1));
process.exit(0);
