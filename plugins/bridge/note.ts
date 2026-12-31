// Notes edge signs for this instance: `<base64url JSON>.<base64url HMAC-SHA256>`. The Go side is internal/note.

import { createHmac, timingSafeEqual } from "node:crypto";

export type Role = "admin" | "member";

/** `project` and `projects` name the own project of people with limited rights. Without them, nobody's are limited. */
export type Note =
	| {
			readonly act: "login";
			readonly sub: string;
			readonly name: string;
			readonly role: Role;
			readonly project?: string;
	  }
	| {
			readonly act: "sync";
			readonly members: readonly string[];
			readonly admins: readonly string[];
			readonly projects?: Readonly<Record<string, string>>;
	  };

type Claims = Note & { readonly aud: string; readonly exp: number; readonly jti: string };

/** Checks notes for instance `aud`. Each note works once; `now` is in milliseconds. */
export class NoteChecker {
	readonly #key: Buffer;
	readonly #aud: string;
	readonly #used = new Map<string, number>();

	constructor(key: string, aud: string) {
		if (key.length < 32) throw new Error("agentruntime: the bridge key is missing or too short");
		this.#key = Buffer.from(key);
		this.#aud = aud;
	}

	/** The note's content, or `undefined` when it is altered, expired, used, or for another instance or action. */
	check<A extends Note["act"]>(text: unknown, act: A, now = Date.now()): Extract<Note, { act: A }> | undefined {
		if (typeof text !== "string" || text.length > 256 * 1024) return undefined;
		const [body, mac, extra] = text.split(".");
		if (!body || !mac || extra !== undefined) return undefined;
		const expected = createHmac("sha256", this.#key).update(body).digest();
		const given = Buffer.from(mac, "base64url");
		if (given.length !== expected.length || !timingSafeEqual(given, expected)) return undefined;
		const claims = JSON.parse(Buffer.from(body, "base64url").toString("utf8")) as Claims;
		if (claims.aud !== this.#aud || claims.act !== act || claims.exp * 1000 <= now) return undefined;
		for (const [jti, exp] of this.#used) if (exp * 1000 <= now) this.#used.delete(jti);
		if (this.#used.has(claims.jti)) return undefined;
		this.#used.set(claims.jti, claims.exp);
		return claims as unknown as Extract<Note, { act: A }>;
	}
}
