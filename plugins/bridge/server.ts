// The sign-in provider `agentruntime`: edge proves who someone is with a signed note, this signs them in to Pi Roam.

import { readFileSync } from "node:fs";
import {
	contribute,
	type Ctx,
	defineFacet,
	PI_WORKSPACE,
	Person,
	type PersonId,
	type PiRoamPrincipal,
	str,
	type WorkspaceId,
	withTicks,
} from "@earendil-works/pi-roam/v1";
import { CodingApp } from "@earendil-works/pi-roam/v1/coding";
import type { HttpResponse } from "@earendil-works/pi-roam/v1/server";
import { SignInFlow, SignInProviders, SignIns } from "@earendil-works/pi-roam/v1/server/sign-in";
import { inPlace, limitedRights } from "./limited.ts";
import { messages } from "./messages.ts";
import { NoteChecker } from "./note.ts";
import { signInPage } from "./page.ts";
import { bridgePlugin } from "./plugin.ts";

const PROVIDER = "agentruntime";
const REFUSED: HttpResponse = { kind: "error", status: 403 };

/** The name AgentRuntime last had for each user, to tell a name from there from one they chose in Pi Roam. */
const Names = bridgePlugin.table("names", { version: 1, columns: { subject: str(), name: str() }, key: ["subject"] });

export default defineFacet((host) => {
	const instance = process.env.AGENTRUNTIME_INSTANCE ?? "";
	const keyFile = process.env.AGENTRUNTIME_BRIDGE_KEY_FILE ?? "/run/agentruntime/bridge-key";
	const notes = new NoteChecker(readFileSync(keyFile, "utf8").trim(), instance);

	contribute(host, bridgePlugin.id("sign-in"), (self) => {
		const flow = self.get(SignInFlow, {});
		const signIns = self.get(SignIns, {});
		const limited = limitedRights(self);
		const names = self.table(Names);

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
		const asServer = <T>(run: (server: Ctx<PiRoamPrincipal>) => Promise<T>) =>
			new Promise<T>((resolve, reject) => {
				jobs.push((server) => run(server).then(resolve, reject));
				wake();
			});

		// Never owner: Pi Roam lets only an owner make owners, and plugins come from the device policy.
		// Refused for someone made owner or removed inside Pi Roam. That must not lock everyone out: edge decides who gets in.
		// With `project`, the name of their own project, their rights are limited: that project is answered. If they can't have
		// one they could not start a chat, so they get the rights of a normal user, and the log says so.
		const setRole = (person: PersonId, role: "admin" | "editor" | "none", subject: string, project?: string) =>
			asServer(async (server) => {
				let own: WorkspaceId | undefined;
				if (project !== undefined) {
					try {
						own = await limited.projectOf(subject, person, project, server);
					} catch (error) {
						console.error(`agentruntime: no project for ${subject}, whose rights are therefore not limited:`, error);
					}
				}
				const at = own === undefined ? role : "participant";
				await inPlace(server, PI_WORKSPACE, (top) =>
					withTicks(top, "share")!.setRole({ party: { kind: "person", person }, role: at }, server),
				);
				if (at === "editor" || at === "admin") {
					await limited.giveSettings(person, server).catch((error: unknown) =>
						console.error(`agentruntime: ${subject} did not get back the shared settings they made:`, error),
					);
				}
				return own;
			}).catch((error: unknown) => {
				const wanted = project === undefined ? role : "limited";
				console.error(`agentruntime: role ${wanted} not set for ${subject}, who keeps the one they had:`, error);
				return undefined;
			});
		// Pi Roam lets only people themselves change their name, so `me` is a request they are signed in with.
		const followName = async (person: PersonId, subject: string, name: string, me: Ctx) => {
			const before = await self.tx((tx) => tx.get(names, { subject }), me);
			if (before?.name === name) return;
			const held = await me.get(Person, { person });
			try {
				const now = held.info.value.name;
				if (now !== name && (before === undefined || before.name === now)) {
					await withTicks(held, "rename")!.renamePerson({ name }, me);
				}
			} finally {
				held.release();
			}
			await self.tx(async (tx) => tx.put(names, { subject, name }), me);
		};
		// Where the page goes after signing in: people with limited rights can't start a chat on the first page.
		const start = (own: WorkspaceId | undefined): Record<string, string> =>
			own === undefined ? {} : { open: `/at/w/${own}?app=${CodingApp}` };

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
					const who = await flow.personOf({ provider: PROVIDER, subject: note.sub }, ctx);
					if (held?.kind === "person" && held.person === who) {
						await followName(who, note.sub, note.name, ctx).catch((error: unknown) =>
							console.error(`agentruntime: ${note.sub} keeps the name they had:`, error),
						);
						const own = await setRole(who, role, note.sub, note.project);
						return { kind: "json", value: start(own) };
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
					if (who === null) await self.tx(async (tx) => tx.put(names, { subject: note.sub, name: note.name }), ctx);
					const own = await setRole(done.person, role, note.sub, note.project);
					// Someone else's sign-in, about to be overwritten in this browser.
					if (held?.kind === "person" && held.signIn !== undefined) {
						await signIns.revoke({ person: held.person, signIn: held.signIn }, ctx);
					}
					return { kind: "json", value: { token: done.issued.token, ...start(own) } };
				},
				// The people who may still be here, with their roles: everyone else's sign-ins end.
				"POST /sync": async (request, ctx) => {
					const body = (await request.json()) as { readonly note?: unknown } | null;
					const note = notes.check(body?.note, "sync");
					if (note === undefined) return REFUSED;
					const members = new Set(note.members);
					const admins = new Set(note.admins);
					const limitedNow = new Set<PersonId>();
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
							const role = !members.has(subject) ? "none" : admins.has(subject) ? "admin" : "editor";
							const own = await setRole(person, role, subject, role === "editor" ? note.projects?.[subject] : undefined);
							if (own !== undefined) limitedNow.add(person);
						}
						after = page.next;
					} while (after !== undefined);
					if (limitedNow.size > 0) {
						await asServer((server) => limited.takeSettings(limitedNow, server)).catch((error: unknown) =>
							console.error("agentruntime: people with limited rights may still change shared settings they made:", error),
						);
					}
					return { kind: "json", value: { ok: true, limited: limitedNow.size } };
				},
			},
		});
	});
});
