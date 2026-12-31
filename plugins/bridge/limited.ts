// Limited rights for users: at the top of Pi Roam they may only read and take part, and each works in a project of their
// own. That keeps the settings everyone shares safe from accidents. It is no wall: all here are one Linux user.

import { mkdirSync } from "node:fs";
import { join } from "node:path";
import {
	type Ctx,
	type FolderPath,
	ManagedThingsList,
	type PersonId,
	PI_WORKSPACE,
	type PiRoamPrincipal,
	ShareList,
	type StoreSelf,
	str,
	type ThingId,
	until,
	Workspace,
	WorkspaceId,
	withTicks,
} from "@earendil-works/pi-roam/v1";
import { Project } from "@earendil-works/pi-roam/v1/coding";
import { makeWorkspace, ServerRuntime, Things } from "@earendil-works/pi-roam/v1/server";
import { bridgePlugin } from "./plugin.ts";

type Server = Ctx<PiRoamPrincipal>;

/** Whose project is whose, by AgentRuntime's user ID. In Pi Roam's own store, so it is backed up with the projects. */
const Projects = bridgePlugin.table("projects", {
	version: 1,
	columns: { subject: str(), project: WorkspaceId, name: str(), folder: str() },
	key: ["subject"],
});

/** What people make to read and write. Anything else at the top is a setting, which reaches everyone's chats. */
const CONTENT: ReadonlySet<string> = new Set([
	"pi.markdown-documents.document",
	"pi.canvas.board",
	"pi.html-widgets.widget",
]);

const get = (server: Server, workspace: WorkspaceId) => server.get(Workspace, { workspace });

/** Runs `use` on `workspace` as the server, which may do anything there. */
export async function inPlace<T>(
	server: Server,
	workspace: WorkspaceId,
	use: (place: Awaited<ReturnType<typeof get>>) => Promise<T>,
): Promise<T> {
	const place = await get(server, workspace);
	try {
		return await use(place);
	} finally {
		place.release();
	}
}

/** A new folder for a person's project. Two of the same name, or a person and an earlier one, never share one. */
export function newFolder(home: string, name: string): FolderPath {
	const people = join(home, "people");
	mkdirSync(people, { recursive: true });
	const base = name.replace(/[^\p{L}\p{N}]+/gu, "-").replace(/^-|-$/g, "").slice(0, 60) || "user";
	for (let n = 1; ; n++) {
		const folder = join(people, n === 1 ? base : `${base}-${n}`);
		try {
			mkdirSync(folder);
			return folder as FolderPath;
		} catch (error) {
			if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
		}
	}
}

export function limitedRights(self: StoreSelf<PiRoamPrincipal>) {
	const projects = self.table(Projects);
	const things = self.get(Things, {});
	const runtime = self.registry(ServerRuntime);

	return {
		/**
		 * The project of `person`, user `subject`, and makes them its Admin: the one they have, back from the archive if it is
		 * there, or a new one if they have none or it was deleted. It follows `name` until someone renames it by hand.
		 */
		async projectOf(subject: string, person: PersonId, name: string, server: Server): Promise<WorkspaceId> {
			let row = await self.tx((tx) => tx.get(projects, { subject }), server);
			const known = row && (await things.archivedOf({ workspaces: [row.project] }, server))[0];
			if (row === undefined || known === undefined) {
				const folder = newFolder(runtime.value.home, name);
				const top = await things.pi({}, server);
				// Not by the person: who has no role at the top yet, or a limited one, may not use the machine a project needs.
				const by = { kind: "plugin", plugin: bridgePlugin.name } as const;
				const made = await makeWorkspace(things, Project, { workspace: top, name, input: { folder }, by }, server);
				row = { subject, project: made.workspace, name, folder };
				const mine = row;
				await self.tx(async (tx) => tx.put(projects, mine), server);
			} else if (known.archived) {
				const back = { workspace: row.project, archived: false };
				await inPlace(server, PI_WORKSPACE, (top) => withTicks(top, "move")!.archiveWorkspace(back, server));
			}
			mkdirSync(row.folder, { recursive: true });
			const { project, name: before } = row;
			await inPlace(server, project, async (place) => {
				const info = place.info.value;
				if (before !== name && info.present && info.name === before) {
					await withTicks(place, "rename")!.setName({ name }, server);
					await self.tx(async (tx) => tx.update(projects, { subject }, { name }), server);
				}
				await withTicks(place, "share")!.setRole({ party: { kind: "person", person }, role: "admin" }, server);
			});
			return project;
		},

		/**
		 * Takes from `persons` the Admin role Pi Roam gave them on each setting they made at the top, as an admin or before
		 * their rights were limited. Chats, projects and documents they made stay theirs, and so do roles someone gave them.
		 */
		async takeSettings(persons: ReadonlySet<PersonId>, server: Server): Promise<void> {
			const workspace = await things.pi({}, server);
			const all = await server.get(ManagedThingsList, { workspace, kind: "" as never, from: "" });
			let settings: ThingId[];
			try {
				const { rows } = await until(all.list, (list) => list !== undefined, server);
				settings = rows.filter((row) => !row.fixed && !CONTENT.has(row.kind)).map(({ thing }) => thing);
			} finally {
				all.release();
			}
			for (const thing of settings) {
				const roles = await server.get(ShareList, { workspace, thing });
				try {
					const { rows } = await until(roles.list, (list) => list !== undefined, server);
					for (const { party, rowHere, by } of rows) {
						if (!rowHere || party.kind !== "person" || !persons.has(party.person)) continue;
						if (by.kind !== "system" || by.as !== "maker") continue;
						await inPlace(server, workspace, (top) => withTicks(top, "share")!.unsetRole({ party, thing }, server));
					}
				} finally {
					roles.release();
				}
			}
		},
	};
}
