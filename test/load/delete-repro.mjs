// Delete while three people open a stopped instance: its container and network must be gone afterwards.
//   sh /src/test/load/node.sh delete-repro.mjs
import { PASSWORD, Person, admin, docker, sleep } from "./load.mjs";

const id = `rp${Date.now().toString(36).slice(-5)}`;
await admin(["instance", "create", id]);
const people = [];
for (let i = 1; i <= 3; i++) {
	const p = new Person(`rp-p${i}`);
	await admin(["user", "add", p.name], `${PASSWORD}
`).catch(() => {});
	await admin(["member", "add", id, p.name]);
	await p.login();
	people.push(p);
}
await people[0].open(id);
people[0].leave(id);
await admin(["instance", "stop", id]);
const opens = people.map((p) => p.open(id).then(() => "ok", (e) => e.message));
await sleep(3000);
await admin(["instance", "delete", id]);
await Promise.all(opens);
await sleep(25_000);
const left = [
	await docker(["ps", "-a", "--format", "{{.Names}} {{.State}}", "--filter", `name=^ar-i-${id}$`]),
	await docker(["network", "ls", "--format", "{{.Name}}", "--filter", `name=^ar-n-${id}$`]),
].filter(Boolean);
console.log(left.length ? `FAIL left over: ${left.join(", ")}` : "PASS nothing left");
process.exit(left.length ? 1 : 0);
