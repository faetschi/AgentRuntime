// alice makes a chat in "it" (new), or finds the one of before again and goes on in it (again <session>).
//   sh /src/test/load/node.sh chat.mjs new|again [session]
import { Person, answered, ctx, sessions, within } from "./load.mjs";

const [how, session] = process.argv.slice(2);
const alice = new Person("alice");
await alice.login();
await alice.open("it");
if (how === "again") {
	const live = alice.live.it;
	live.talk = await live.client.get(sessions.AgentConversation, { session: JSON.parse(session), conversation: "1" }, ctx);
	await within(60, "the old answer", () => answered(live.talk, "TASK-alice-1"));
	await alice.task("it"); // TASK-alice-1 again would find the old answer, so one more
}
await alice.task("it");
console.log("SESSION", JSON.stringify(alice.session ?? JSON.parse(session)));
process.exit(0);
