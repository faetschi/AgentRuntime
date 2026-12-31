import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHmac, randomUUID } from "node:crypto";
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { NoteChecker } from "../note.ts";

const key = "k".repeat(64);
const now = 1_000_000_000_000;
const sign = (body: string, secret = key) => body + "." + createHmac("sha256", secret).update(body).digest("base64url");
const make = (claims: object = {}, secret = key) => {
	const all = { aud: "it", act: "login", sub: "1", name: "A", role: "member", exp: now / 1000 + 60, jti: randomUUID(), ...claims };
	return sign(Buffer.from(JSON.stringify(all)).toString("base64url"), secret);
};
const checker = () => new NoteChecker(key, "it");

test("a valid note is read", () => {
	assert.equal(checker().check(make(), "login", now)?.sub, "1");
});

test("an altered note is refused", () => {
	const [body, mac] = make().split(".") as [string, string];
	const forged = Buffer.from(JSON.stringify({ ...JSON.parse(Buffer.from(body, "base64url").toString()), role: "admin" }));
	for (const bad of [`${forged.toString("base64url")}.${mac}`, `${body}.${mac.slice(0, -4)}AAAA`, make({}, "o".repeat(64))]) {
		assert.equal(checker().check(bad, "login", now), undefined);
	}
});

test("an expired note is refused", () => {
	assert.equal(checker().check(make(), "login", now + 60_000), undefined);
});

test("a note works once, even after other notes and refusals", () => {
	const notes = checker();
	const text = make();
	assert.ok(notes.check(text, "login", now));
	assert.ok(notes.check(make(), "login", now + 1));
	assert.equal(notes.check(text, "login", now + 59_000), undefined);
});

test("a note for another instance or action is refused", () => {
	assert.equal(checker().check(make({ aud: "legal" }), "login", now), undefined);
	assert.equal(checker().check(make(), "sync", now), undefined);
	assert.equal(checker().check(make({ act: "sync", members: [] }), "login", now), undefined);
});

test("malformed input is refused without throwing", () => {
	for (const bad of [undefined, null, 1, {}, [], "", ".", "a", "a.", ".b", "a.b", "a.b.c", "ä.ö", make() + ".x"]) {
		assert.equal(checker().check(bad, "login", now), undefined, String(bad));
	}
});

test("a very large note is refused, a large member list is not", () => {
	assert.equal(checker().check(make({ name: "x".repeat(300_000) }), "login", now), undefined);
	const members = Array.from({ length: 5000 }, () => randomUUID());
	assert.equal(checker().check(make({ act: "sync", members }), "sync", now)?.members.length, 5000);
});

test("a short bridge key stops the plugin", () => {
	assert.throws(() => new NoteChecker("short", "it"));
});

const repo = fileURLToPath(new URL("../../../", import.meta.url));
const hasGo = (() => {
	try {
		execFileSync("go", ["version"], { stdio: "ignore" });
		return true;
	} catch {
		return false;
	}
})();

test("notes made by Go's internal/note are accepted", { skip: !hasGo && "Go is not installed" }, () => {
	// Inside the module, so it may import internal/; the leading underscore hides it from ./... patterns.
	const dir = `${repo}_notecheck-${process.pid}`;
	mkdirSync(dir);
	try {
		writeFileSync(
			`${dir}/main.go`,
			`package main
import ("fmt"; "github.com/faetschi/agentruntime/internal/note")
func main() {
	fmt.Println(note.Login("${key}", "it", "7", "Zoë <b>", "admin", ""))
	fmt.Println(note.Sync("${key}", "it", []string{"7", "8"}, []string{"8"}, nil))
	fmt.Println(note.Sync("${key}", "it", nil, nil, nil))
	fmt.Println(note.Login("${key}", "it", "7", "Zoë", "member", "Zoë (zoe)"))
	fmt.Println(note.Sync("${key}", "it", []string{"7"}, nil, map[string]string{"7": "Zoë (zoe)"}))
}
`,
		);
		const [login, sync, none, limited, projects] = execFileSync("go", ["run", `./_notecheck-${process.pid}`], { cwd: repo, encoding: "utf8" })
			.trim()
			.split("\n");
		const notes = checker();
		assert.deepEqual(
			(({ sub, name, role, project }) => ({ sub, name, role, project }))(notes.check(login, "login")!),
			{ sub: "7", name: "Zoë <b>", role: "admin", project: undefined },
		);
		assert.deepEqual(notes.check(sync, "sync")?.members, ["7", "8"]);
		assert.equal(notes.check(sync, "sync"), undefined);
		const nobody = notes.check(none, "sync");
		assert.deepEqual([nobody?.members, nobody?.projects], [[], undefined]);
		assert.equal(notes.check(limited, "login")?.project, "Zoë (zoe)");
		assert.deepEqual(notes.check(projects, "sync")?.projects, { "7": "Zoë (zoe)" });
	} finally {
		rmSync(dir, { recursive: true, force: true });
	}
});
