// The admin pages in a real Chrome, over its debugging protocol. Run by TestInBrowser.
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const { CHROME, PORT, HOST, PASSWORD, SHOTS } = process.env;
const site = "https://" + HOST;
const profile = mkdtempSync(join(tmpdir(), "ar-chrome-"));
const chrome = spawn(CHROME, ["--headless=new", "--remote-debugging-port=0", "--user-data-dir=" + profile, "--no-first-run", "--ignore-certificate-errors",
	`--host-resolver-rules=MAP ${HOST} 127.0.0.1:${PORT}`, "about:blank"], { stdio: ["ignore", "ignore", "pipe"] });
const address = await new Promise((found, fail) => {
	let all = "";
	chrome.stderr.on("data", d => { all += d; const m = all.match(/ws:\/\/\S+/); if (m) found(m[0]); });
	chrome.on("exit", () => fail(new Error("Chrome ended: " + all)));
});
const socket = new WebSocket(address);
await new Promise(open => { socket.onopen = open; });
let last = 0, failed = 0;
const waiting = new Map(), listeners = new Set();
socket.onmessage = ({ data }) => {
	const m = JSON.parse(data);
	if (m.id) { const w = waiting.get(m.id); waiting.delete(m.id); m.error ? w.fail(new Error(m.error.message)) : w.done(m.result); } else listeners.forEach(l => l(m));
};
const send = (method, params = {}, sessionId) => new Promise((done, fail) => { waiting.set(++last, { done, fail }); socket.send(JSON.stringify({ id: last, method, params, sessionId })); });
const sleep = ms => new Promise(r => setTimeout(r, ms));

const { targetId } = await send("Target.createTarget", { url: "about:blank" });
const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
const page = (method, params) => send(method, params, sessionId);
for (const domain of ["Page", "Runtime", "Network", "Log", "Fetch"]) if (domain !== "Fetch") await page(domain + ".enable");
const problems = [];
listeners.add(m => {
	if (m.method === "Runtime.exceptionThrown") problems.push(m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text);
	if (m.method === "Log.entryAdded" && m.params.entry.source === "security") problems.push(m.params.entry.text);
});
const js = async (expression) => {
	const r = await page("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
	if (r.exceptionDetails) throw new Error(expression.slice(0, 200) + "\n" + (r.exceptionDetails.exception?.description ?? r.exceptionDetails.text));
	return r.result.value;
};
const until = async (what, expression) => {
	for (let n = 0; n < 300; n++) { try { if (await js(expression)) return true; } catch { /* between two pages */ } await sleep(50); }
	console.log("  timed out:", what);
	return false;
};
const loaded = async act => {
	const done = new Promise(r => { const l = m => { if (m.method === "Page.loadEventFired") { listeners.delete(l); r(); } }; listeners.add(l); });
	await act();
	await Promise.race([done, sleep(15000)]);
};
const open = path => loaded(() => page("Page.navigate", { url: site + path }));
const ok = (what, is) => { console.log((is ? "ok    " : "FAIL  ") + what); if (!is) failed++; };
const type = text => page("Input.insertText", { text });
const key = async (name, code = name, vk = 0, modifiers = 0) => { for (const t of ["keyDown", "keyUp"]) await page("Input.dispatchKeyEvent", { type: t, key: name, code, windowsVirtualKeyCode: vk, modifiers, text: t === "keyDown" && name === "Enter" ? "\r" : undefined }); };
const tab = () => key("Tab", "Tab", 9), escape = () => key("Escape", "Escape", 27), enter = () => key("Enter", "Enter", 13);
const q = s => `document.querySelector(${JSON.stringify(s)})`;
const choose = (s, value) => js(`{ const e = ${q(s)}; e.value = ${JSON.stringify(value)}; e.dispatchEvent(new Event("change", { bubbles: true })); 0 }`);
const fill = async (s, text) => { await js(`{ const e = ${q(s)}; e.focus(); e.select(); 0 }`); await type(text); };
const click = s => js(`${q(s)}.click()`);

// intercept answers requests to an address itself, as a server or network in trouble would.
let answer;
listeners.add(async m => { if (m.method === "Fetch.requestPaused") try { await answer(m.params); } catch { /* the page is gone */ } });
const intercept = async (urlPattern, f) => { answer = f; await page("Fetch.enable", { patterns: [{ urlPattern }] }); };
const goOn = p => page("Fetch.continueRequest", { requestId: p.requestId });

try {
	await open("/");
	await fill("[name=name]", "ann");
	await fill("[name=password]", PASSWORD);
	await loaded(() => click("main button"));
	ok("logged in", await until("the list", `document.body.className === "portal"`));
	ok("no script on the portal", await js(`!document.querySelector("script") && !document.documentElement.classList.contains("js")`));

	const kim = "form:has([name=user][value=kim]) ", role = kim + "select", sign = kim + ".sign";
	await open("/admin/instances/legal");
	ok("Save buttons are hidden", await js(`${q(kim + "button")}.checkVisibility() === false`));
	await choose(role, "admin");
	ok("auto-save says Saved", await until("Saved", `${q(sign)}.textContent === "Saved"`));
	await open("/admin/instances/legal");
	ok("and it is", await js(`${q(role)}.value === "admin"`));

	await intercept("*/members", p => page("Fetch.fulfillRequest", { requestId: p.requestId, responseCode: 503, body: btoa(`{"error":"Out of order."}`) }));
	await choose(role, "member");
	ok("an error is shown", await until("the error", `${q(sign)}.textContent === "Out of order."`));
	ok("and the old value is back", await js(`${q(role)}.value === "admin"`));
	await intercept("*/members", p => page("Fetch.failRequest", { requestId: p.requestId, errorReason: "ConnectionReset" }));
	await choose(role, "member");
	ok("no answer is no Saved", await until("the message", `${q(sign)}.textContent.startsWith("No answer")`) && await js(`${q(role)}.value === "admin"`));

	// The first of two quick changes is slow: the second is sent after it, and wins.
	const sent = [];
	let release;
	const held = new Promise(r => { release = r; });
	await intercept("*/members", async p => { sent.push(/role=(\w+)/.exec(p.request.postData)[1]); if (sent.length === 1) await held; await goOn(p); });
	await choose(role, "member");
	await until("the first request", `${q(sign)}.textContent === "Saving"`);
	await sleep(100);
	const early = await js(`${q(sign)}.textContent`);
	await choose(role, "admin");
	await sleep(50);
	await choose(role, "member");
	await sleep(50);
	await choose(role, "admin");
	release();
	ok("not Saved before the server said so", early === "Saving");
	ok("the last change wins", await until("Saved", `${q(sign)}.textContent === "Saved"`) && sent.join() === "member,admin");
	await page("Fetch.disable");
	await choose(role, "member");
	await until("Saved", `${q(sign)}.textContent === "Saved"`);
	await open("/admin/instances/legal");
	ok("as the server has it", await js(`${q(role)}.value === "member"`));

	const alex = "form:has([name=user][value=alex]) select";
	await choose(alex, "member");
	ok("taking away the last Admin asks", await until("the question", `document.querySelector("dialog[open]")?.textContent.includes("no Admin")`));
	ok("with Cancel in focus", await js(`document.activeElement.textContent === "Cancel"`));
	await escape();
	ok("and no is no", await until("the old role", `!document.querySelector("dialog") && ${q(alex)}.value === "admin"`));

	await js(`${q("[role=switch]")}.click()`);
	ok("the switch saves", await until("Saved", `${q(".do .sign")}.textContent === "Saved"`));
	await js(`${q("[role=switch]")}.click()`);
	await until("Saved again", `${q(".do .sign")}.textContent === "Saved"`);
	await sleep(300);
	await open("/admin/instances/legal");
	ok("and off again", await js(`!${q("[role=switch]")}.checked`));

	await fill(".rename textarea", "x".repeat(81));
	await enter();
	ok("a name that is too long is refused", await until("the message", `${q(".rename .sign")}.textContent.includes("at most 80 characters, not 81")`));
	ok("and not lost", await js(`${q(".rename textarea")}.value.length === 81`));
	await js(`${q(".rename textarea")}.focus()`);
	await escape();
	ok("Escape brings the old one back", await js(`${q(".rename textarea")}.value === "Legal department"`));
	await fill(".rename textarea", "Legal & Co");
	await enter();
	ok("renamed in place", await until("Saved", `${q(".rename .sign")}.textContent === "Saved"`) && await js(`document.title.startsWith("Legal & Co")`));
	await fill(".rename textarea", "Legal department");
	await enter();
	await until("Saved", `${q(".rename .sign")}.textContent === "Saved"`);

	await click(".stop");
	ok("Stop asks first", await until("the question", `document.querySelector("dialog[open] h1")?.textContent === "Stop Legal department?"`));
	await click("dialog .cancel");
	ok("and can be cancelled", await until("closed", `!document.querySelector("dialog")`));
	await click(".do .menu summary");
	ok("the menu opens", await js(`${q(".do .menu")}.open`));
	await escape();
	ok("and closes with Escape", await js(`!${q(".do .menu")}.open && document.activeElement === ${q(".do .menu summary")}`));
	await fill("[name=user][list]", "Bob Brandt");
	await loaded(() => click(".add button"));
	ok("a person is added by the name people see", await js(`location.search === "?done=saved" && !!document.querySelector("form [name=user][value=bob]")`));

	await open("/admin/new-instance");
	await fill("#f-name", "Büro München");
	ok("the ID follows the name", await until("the ID", `${q("#f-id")}.value === "buero-muenchen"`));
	ok("a green tick", await until("the tick", `document.querySelectorAll(".field.good").length === 2`));
	await fill("#f-id", "legal");
	await tab();
	ok("a taken ID", await until("the message", `${q("#r-id")}.textContent === "“legal” is taken."`));
	await click(".use");
	ok("and one that is free", await until("the tick", `${q("#f-id")}.value === "legal-2" && ${q(".field:has(#f-id)")}.classList.contains("good")`));
	await fill("#f-name", "Something else");
	await sleep(700);
	ok("an ID of one's own stays", await js(`${q("#f-id")}.value === "legal-2"`));
	await fill("#f-id", "Bad_ID");
	await enter();
	ok("nothing is sent with a mistake", await until("the message", `${q("#r-id")}.textContent.includes("only a-z")`) && await js(`location.pathname === "/admin/new-instance" && ${q("#f-name")}.value === "Something else"`));
	await fill("#f-id", "old");
	await tab();
	ok("the ID of a deleted instance offers its data", await until("the tick box", `!${q(".old")}.hidden`));
	await click("[name=reuse]");
	await loaded(() => click(".form button:not(.use)"));
	ok("and creates with it", await js(`location.pathname === "/admin/instances/old"`));

	await open("/admin/new-person");
	await fill("#f-name", "nora lindström");
	await fill("#f-password", "winter26");
	await tab();
	ok("a short password", await until("the message", `${q("#r-password")}.textContent === "Too short: 8 of 12."`));
	await fill("#f-password", "ü".repeat(37));
	await tab();
	ok("a password that is too long in bytes", await until("the message", `${q("#r-password")}.textContent === "Too long: 74 of 72 bytes."`));
	ok("a wrong user name", await until("the message", `${q("#r-name")}.textContent.includes("without accents")`));

	// By keyboard alone: everything can be reached and shows it.
	await open("/admin/instances/legal");
	const seen = await (async () => {
		const names = new Set();
		for (let n = 0; n < 60; n++) {
			await tab();
			const at = await js(`(() => { const e = document.activeElement; if (e === document.body) return ""; const s = getComputedStyle(e), l = getComputedStyle(e.closest("label") ?? e);
				return (s.outlineStyle !== "none" || l.outlineStyle !== "none" ? "" : "NO FOCUS ") + e.tagName + ":" + (e.getAttribute("aria-label") ?? e.name ?? "") + e.textContent.trim().slice(0, 20); })()`);
			if (at) names.add(at);
		}
		return [...names];
	})();
	ok("focus is always visible", !seen.some(s => s.startsWith("NO FOCUS")));
	ok("the keyboard reaches everything", ["Back up", "Stop", "Remove Mia Chen", "Role of Mia Chen", "More for", "AI key", "Delete instance", "About members"].every(w => seen.some(s => s.includes(w))));

	// Without script.
	await page("Emulation.setScriptExecutionDisabled", { value: true });
	await open("/admin/instances/legal");
	ok("without script there are Save buttons", await js(`${q(kim + "button")}.checkVisibility()`));
	await js(`${q(role)}.value = "admin"`);
	await loaded(() => click(kim + "button"));
	ok("and they save", await js(`location.search === "?done=saved" && ${q(role)}.value === "admin"`));
	await js(`${q(role)}.value = "member"`);
	await loaded(() => click(kim + "button"));
	await loaded(() => click(".stop"));
	ok("Stop asks on a page of its own", await js(`location.pathname === "/admin/instances/legal/stop" && !!document.querySelector("form.ask")`));
	await open("/admin/new-instance");
	await js(`${q("#f-name")}.value = "Legal two"; ${q("#f-id")}.value = "legal"`);
	await loaded(() => click(".form button"));
	ok("the same message after sending", await js(`${q("#r-id")}.textContent === "“legal” is taken." && ${q("#f-name")}.value === "Legal two" && ${q("#f-id")}.value === "legal"`));
	await page("Emulation.setScriptExecutionDisabled", { value: false });

	// Every page, for contrast, size and sideways scrolling.
	const look = `(phone => {
		const out = [], cv = document.createElement("canvas").getContext("2d", { willReadFrequently: true });
		const end = document.body.getBoundingClientRect().bottom + scrollY;
		if (document.scrollingElement.scrollHeight > Math.max(end, innerHeight) + 1) out.push("longer than its body: " + [...document.querySelectorAll("body *")].filter(e => e.getBoundingClientRect().bottom + scrollY > end + 1).slice(0, 3).map(e => e.outerHTML.slice(0, 120)));
		if (document.scrollingElement.scrollWidth > innerWidth) out.push("scrolls sideways: " + [...document.querySelectorAll("main *")].filter(e => e.getBoundingClientRect().right > innerWidth + 1).slice(0, 3).map(e => e.tagName + "." + (e.className.baseVal ?? e.className)));
		const rgb = s => { cv.clearRect(0, 0, 1, 1); cv.fillStyle = s; cv.fillRect(0, 0, 1, 1); return [...cv.getImageData(0, 0, 1, 1).data]; };
		const light = c => { const [r, g, b] = c.map(v => (v /= 255) <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4); return .2126 * r + .7152 * g + .0722 * b; };
		const under = e => { for (; e; e = e.parentElement) { const c = rgb(getComputedStyle(e).backgroundColor); if (c[3] > 127) return c; } return [255, 255, 255]; };
		for (const e of document.querySelectorAll("body *")) {
			const box = e.getBoundingClientRect();
			if (!e.checkVisibility() || box.width < 3) continue;
			if ([...e.childNodes].some(n => n.nodeType === 3 && n.data.trim())) {
				const [a, z] = [light(rgb(getComputedStyle(e).color)), light(under(e))].sort((x, y) => y - x), k = (a + .05) / (z + .05);
				if (k < 4.5) out.push("contrast " + k.toFixed(2) + " " + e.tagName + "." + e.className + " " + e.textContent.trim().slice(0, 30));
			}
			if (e.matches("a, button, summary, input:not([type=hidden]), select, textarea")) {
				if (!(e.getAttribute("aria-label") || e.textContent.trim() || e.labels?.length)) out.push("no name: " + e.outerHTML.slice(0, 90));
				const t = (e.closest("label") ?? e).getBoundingClientRect();
				if (phone && !e.matches(".chip, .skip, p:not(.crumb, .hint, .links, .buttons, .end, .pages) > a, li > span > a, #latest li a, .audit a") && t.height < 43.5) out.push("small " + Math.round(t.width) + "x" + Math.round(t.height) + " " + e.tagName + "." + e.className + " " + e.textContent.trim().slice(0, 30));
			}
		}
		return [...new Set(out)];
	})`;
	const pages = { overview: "", people: "/people", "people-none": "/people?q=zzz", "person-new": "/new-person", person: "/people/tom", "person-self": "/people/ann", "person-disabled": "/people/kim", "person-disable": "/people/tom/disable",
		"person-delete": "/people/tom/delete", instances: "/instances", "instance-new": "/new-instance", instance: "/instances/legal", "instance-silent": "/instances/support", "instance-stopped": "/instances/sales", "instance-empty": "/instances/old",
		"instance-stop": "/instances/legal/stop", "instance-backup": "/instances/legal/backup", "instance-remove": "/instances/legal/members/mia/remove", "instance-delete": "/instances/legal/delete", keys: "/keys", key: "/keys/legal-team", "key-plain": "/keys/marketing",
		"key-new": "/new-key", "key-replace": "/keys/legal-team/replace", "key-delete": "/keys/legal-team/delete", audit: "/audit", help: "/help" };
	await open("/admin/instances"); // starts measuring the disks
	await sleep(500);
	const shot = async name => {
		if (!SHOTS) return;
		const { data } = await page("Page.captureScreenshot", { captureBeyondViewport: true, clip: await js(`({ x: 0, y: 0, width: innerWidth, height: Math.max(innerHeight, document.documentElement.scrollHeight), scale: 1 })`) });
		writeFileSync(join(SHOTS, name + ".png"), Buffer.from(data, "base64"));
	};
	for (const width of [1440, 390]) for (const scheme of ["light", "dark"]) {
		await page("Emulation.setDeviceMetricsOverride", { width, height: width > 400 ? 900 : 844, deviceScaleFactor: 1, mobile: false });
		await page("Emulation.setScrollbarsHidden", { hidden: true });
		await page("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: scheme }, { name: "prefers-reduced-motion", value: "reduce" }] });
		for (const [name, path] of Object.entries({ ...pages, portal: null })) {
			await open(path === null ? "/" : "/admin" + path);
			const wrong = await js(look + `(${width < 400})`);
			if (wrong.length) ok(`${name} ${width} ${scheme}: ${wrong.slice(0, 8).join("; ")}`, false);
			await shot(`${name}-${width}-${scheme}`);
		}
		await open("/admin/instances/legal");
		await click(".stop");
		await until("the question", `!!document.querySelector("dialog[open]")`);
		if (SHOTS) writeFileSync(join(SHOTS, `question-${width}-${scheme}.png`), Buffer.from((await page("Page.captureScreenshot")).data, "base64"));
		await open("/admin/new-instance");
		await fill("#f-name", "Legal");
		await until("the ID", `${q("#f-id")}.value !== ""`);
		await fill("#f-id", "legal");
		await js(`document.activeElement.blur()`);
		await until("the message", `!!document.querySelector(".use")`);
		await shot(`instance-new-taken-${width}-${scheme}`);
	}
	// The longest name there can be, without a space.
	await open("/admin/instances/legal");
	await fill(".rename textarea", "W".repeat(80));
	await enter();
	await until("Saved", `${q(".rename .sign")}.textContent === "Saved"`);
	for (const width of [390, 1440]) for (const path of ["", "/instances", "/instances/legal", "/instances/legal/stop", "/keys", "/keys/legal-team", "/people", "/people/mia", "/audit"]) {
		await page("Emulation.setDeviceMetricsOverride", { width, height: 844, deviceScaleFactor: 1, mobile: false });
		await open("/admin" + path);
		const wide = (await js(look + "(false)")).filter(w => w.startsWith("scrolls"));
		if (wide.length) ok(`a long name on /admin${path} at ${width}: ${wide}`, false);
		if (path === "/instances/legal") await shot("long-name-" + width);
	}
	await page("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: false });
	await page("Network.clearBrowserCookies");
	await open("/");
	const wrong = await js(look + "(true)");
	ok("login page " + wrong.join("; "), !wrong.length);
	await shot("login-390-dark");
	ok("no script errors, nothing the policy blocked: " + problems.join("; "), !problems.length);
} catch (e) {
	ok(e.stack, false);
} finally {
	chrome.removeAllListeners("exit");
	const ended = new Promise(r => chrome.on("exit", r));
	await send("Browser.close").catch(() => chrome.kill());
	await Promise.race([ended, sleep(5000)]);
	try { rmSync(profile, { recursive: true, force: true, maxRetries: 5 }); } catch { /* Windows still holds it */ }
}
process.exit(failed ? 1 : 0);
