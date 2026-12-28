// The sign-in provider `agentruntime`: edge proves who someone is with a signed note, this signs them in to Pi Roam.

import { readFileSync } from "node:fs";
import {
	contribute,
	type Ctx,
	defineFacet,
	PI_WORKSPACE,
	type PersonId,
	type PiRoamPrincipal,
	Workspace,
	withTicks,
} from "@earendil-works/pi-roam/v1";
import type { HttpResponse } from "@earendil-works/pi-roam/v1/server";
import { SignInFlow, SignInProviders, SignIns } from "@earendil-works/pi-roam/v1/server/sign-in";
import { messages } from "./messages.ts";
import { NoteChecker } from "./note.ts";
import { signInPage } from "./page.ts";
import { bridgePlugin } from "./plugin.ts";

const PROVIDER = "agentruntime";
const REFUSED: HttpResponse = { kind: "error", status: 403 };

export default defineFacet((host) => {
	const instance = process.env.AGENTRUNTIME_INSTANCE ?? "";
	const keyFile = process.env.AGENTRUNTIME_BRIDGE_KEY_FILE ?? "/run/agentruntime/bridge-key";
	const notes = new NoteChecker(readFileSync(keyFile, "utf8").trim(), instance);

	contribute(host, bridgePlugin.id("sign-in"), (self) => {
		const flow = self.get(SignInFlow, {});
		const signIns = self.get(SignIns, {});

		// Routes run as whoever asks (no one yet), and roles must be written as the server. The server's context ends with
		// its call, so one call stays open and takes the role writes in turn.
		const jobs: ((server: Ctx<PiRoamPrincipal>) => Promise<void>)[] = [];
		let wake = () => {};
		self.onLive(async (server) => {
			server.abortSignal?.addEventListener("abort", () => wake(), { once: true });
			while (!server.abortSignal?.aborted) {
				const job = jobs.shift();
				if (job !== undefined) await job(server);
				else await new Promise<void>((resolve) => (wake = resolve));
			}
		});
		const asServer = (run: (server: Ctx<PiRoamPrincipal>) => Promise<void>) =>
			new Promise<void>((resolve, reject) => {
				jobs.push((server) => run(server).then(resolve, reject));
				wake();
			});

		// Never owner: Pi Roam lets only an owner make owners, and plugins come from the device policy.
		// Refused for someone made owner or removed inside Pi Roam. That must not lock everyone out: edge decides who gets in.
		const setRole = (person: PersonId, role: "admin" | "editor" | "none") =>
			asServer(async (server) => {
				const pi = await server.get(Workspace, { workspace: PI_WORKSPACE });
				try {
					await withTicks(pi, "share")!.setRole({ party: { kind: "person", person }, role }, server);
				} finally {
					pi.release();
				}
			}).catch((error: unknown) => console.error(`agentruntime: role ${role} not set:`, error));

		self.contribute(SignInProviders, {
			name: PROVIDER,
			title: messages.message("provider"),
			routes: {
				"GET /": async (request) => ({ kind: "html", body: signInPage(request.nonce) }),
				"POST /": async (request, ctx) => {
					const body = (await request.json()) as { readonly note?: unknown } | null;
					const note = notes.check(body?.note, "login");
					if (note === undefined) return REFUSED;
					const role = note.role === "admin" ? "admin" : "editor";
					// Keep the browser's sign-in if it is this person's, or one piles up with each opening.
					const bearer = request.headers.get("authorization")?.replace(/^Bearer /i, "");
					const held = bearer === undefined ? null : await signIns.verify(bearer, ctx);
					if (held?.kind === "person") {
						const who = await flow.personOf({ provider: PROVIDER, subject: note.sub }, ctx);
						if (held.person === who) {
							await setRole(who, role);
							return { kind: "json", value: {} };
						}
					}
					const done = await flow.complete(
						{
							provider: PROVIDER,
							subject: note.sub,
							name: note.name,
							makes: "person",
							label: "AgentRuntime",
							kind: "browser",
						},
						ctx,
					);
					if (done.kind !== "signed-in") return REFUSED;
					await setRole(done.person, role);
					// Someone else's sign-in, about to be overwritten in this browser.
					if (held?.kind === "person" && held.signIn !== undefined) {
						await signIns.revoke({ person: held.person, signIn: held.signIn }, ctx);
					}
					return { kind: "json", value: { token: done.issued.token } };
				},
				// The people who may still be here, with their roles: everyone else's sign-ins end.
				"POST /sync": async (request, ctx) => {
					const body = (await request.json()) as { readonly note?: unknown } | null;
					const note = notes.check(body?.note, "sync");
					if (note === undefined) return REFUSED;
					const members = new Set(note.members);
					const admins = new Set(note.admins);
					let after: string | undefined;
					do {
						const page = await flow.identities.ofProvider.page(
							{ provider: PROVIDER },
							100,
							ctx,
							after === undefined ? {} : { after },
						);
						const gone = page.items.filter(({ subject }) => !members.has(subject)).map(({ person }) => person);
						// Every sign-in of theirs, not only this provider's: they may have linked another device.
						if (gone.length > 0) await signIns.revokeOf({ persons: gone }, ctx);
						for (const { subject, person } of page.items) {
							await setRole(person, !members.has(subject) ? "none" : admins.has(subject) ? "admin" : "editor");
						}
						after = page.next;
					} while (after !== undefined);
					return { kind: "json", value: { ok: true } };
				},
			},
		});
	});
});
