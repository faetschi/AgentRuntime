// The instance page in a real Chrome against a real edge: TestPageInChrome in internal/edge starts it.
import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { after, before, test } from "node:test";
import { type Browser, type BrowserContext, type Page, chromium } from "playwright-core";

const url = process.env.PAGE_URL ?? "";
const only = { skip: url ? false : "run by TestPageInChrome" };
const wrong: string[] = []; // what no page may do

let browser: Browser;
before(async () => {
	if (url) browser = await chromium.launch({ channel: "chrome" });
});
after(() => browser?.close());

async function open(options: Parameters<Browser["newContext"]>[0] = {}): Promise<Page> {
	const context: BrowserContext = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 1034 }, ...options });
	context.setDefaultTimeout(5000);
	await context.addCookies([{ name: "__Host-agentruntime", value: process.env.PAGE_SESSION ?? "", url, secure: true, httpOnly: true }]);
	const page = await context.newPage();
	page.on("console", (m) => /Content Security Policy|React|Base UI/.test(m.text()) && wrong.push(m.text()));
	page.on("pageerror", (e) => wrong.push(String(e)));
	page.on("request", (r) => r.url().startsWith(url) || wrong.push(`asked ${r.url()}`));
	await page.goto(`${url}/admin/instances/legal`);
	await page.getByRole("heading", { level: 1 }).waitFor();
	return page;
}
const close = (page: Page) => page.context().close();
const role = (page: Page, who: string) => page.getByRole("combobox", { name: `Role of ${who}` });

test("pictures", { skip: !process.env.SHOTS && "set SHOTS to a folder" }, async () => {
	const dir = process.env.SHOTS as string;
	mkdirSync(dir, { recursive: true });
	for (const [width, height] of [[1440, 1034], [390, 844]]) {
		for (const colorScheme of ["light", "dark"] as const) {
			const page = await open({ viewport: { width, height }, colorScheme });
			const shot = (name: string, fullPage = false) => page.screenshot({ path: `${dir}/${name}-${width}-${colorScheme}.png`, fullPage });
			await shot("instance", true);
			await page.getByRole("button", { name: "Stop" }).click();
			await page.waitForTimeout(250);
			await shot("stop");
			await page.keyboard.press("Escape");
			await page.getByRole("combobox", { name: "Add a person" }).fill("jo");
			await page.waitForTimeout(250);
			await shot("add");
			await page.keyboard.press("Escape");
			await page.getByRole("combobox", { name: "AI key" }).click();
			await page.waitForTimeout(250);
			await shot("key");
			await close(page);
		}
	}
});

test("a role is saved by keyboard, and only then called saved", only, async () => {
	const page = await open();
	let release = () => {};
	const held = new Promise<void>((r) => (release = r));
	await page.route("**/members", async (route) => {
		await held;
		await route.continue();
	});
	await role(page, "Mia Chen").focus();
	await page.keyboard.press("Enter");
	await page.keyboard.press("ArrowDown");
	await page.keyboard.press("Enter");
	await page.getByText("Saving", { exact: true }).waitFor();
	assert.equal(await page.getByText("Saved", { exact: true }).count(), 0);
	release();
	await page.getByText("Saved", { exact: true }).waitFor();
	await page.reload();
	await page.waitForFunction(() => document.querySelector('[aria-label="Role of Mia Chen"]')?.textContent === "Admin");
	await close(page);
});

test("after an error the old value is back", only, async () => {
	const page = await open();
	for (const [fail, text] of [
		[{ status: 503, contentType: "text/html", body: "<h1>Something went wrong" }, "Not done. Try again in a moment."],
		[{ status: 400, contentType: "application/json", body: '{"error":"No."}' }, "No."],
		["abort", "No answer, so it is not known if this was done."],
	] as const) {
		await page.route("**/members", (route) => (fail === "abort" ? route.abort() : route.fulfill(fail)));
		await role(page, "Priya Nair").click();
		await page.getByRole("option", { name: "Admin" }).click();
		await page.getByText(text).waitFor();
		assert.equal(await role(page, "Priya Nair").textContent(), "User");
		assert.equal(await page.getByText("Saved", { exact: true }).count(), 0);
		await page.unroute("**/members");
	}
	await page.route("**/api/instances/legal", (route) => route.abort());
	await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
	await page.getByText("The server does not answer. What you see may be old.").waitFor();
	await close(page);
});

test("the name: Escape brings the old one back, the server's refusal is shown, Enter saves", only, async () => {
	const page = await open();
	const heading = page.getByRole("heading", { level: 1 });
	const field = page.getByRole("textbox", { name: "Name of the instance" });
	await page.getByRole("button", { name: "Rename" }).click();
	await field.fill("Something else");
	await field.press("Escape");
	await heading.waitFor();
	assert.equal(await heading.textContent(), "Legal department");
	assert.equal(await page.evaluate(() => document.activeElement?.getAttribute("aria-label")), "Rename");
	await page.keyboard.press("Enter");
	await field.fill(" ");
	await field.press("Enter");
	await page.locator("[role=status]", { hasText: /name/i }).waitFor();
	await field.fill("Legal team");
	await field.press("Enter");
	await page.getByText("Saved", { exact: true }).waitFor();
	assert.equal(await heading.textContent(), "Legal team");
	assert.equal(await page.title(), "Legal team – AgentRuntime");
	await close(page);
});

test("a person is found and added by keyboard, and the last Admin needs a yes", only, async () => {
	const page = await open();
	await page.getByRole("combobox", { name: "Add a person" }).focus();
	await page.keyboard.type("berg");
	await page.getByRole("option", { name: "Jo Berg" }).waitFor();
	await page.keyboard.press("Enter");
	await page.getByRole("button", { name: "Add", exact: true }).click();
	await role(page, "Jo Berg").waitFor();

	for (const who of ["Mia Chen", "Alex Weber"]) {
		await role(page, who).click();
		await page.getByRole("option", { name: "User" }).click();
		await page.getByRole("option").first().waitFor({ state: "detached" });
	}
	const ask = page.getByRole("alertdialog", { name: "Make Alex Weber a User?" });
	await ask.getByText("will have no Admin").waitFor();
	await ask.getByRole("button", { name: "Cancel" }).click();
	await ask.waitFor({ state: "hidden" });
	assert.equal(await role(page, "Alex Weber").textContent(), "Admin");
	await close(page);
});

test("stop asks once, and tells the end", only, async () => {
	const page = await open();
	let sent = 0;
	page.on("request", (r) => r.method() === "POST" && sent++);
	await page.getByRole("button", { name: "Stop" }).click();
	const ask = page.getByRole("alertdialog");
	await ask.waitFor();
	assert.ok(await ask.evaluate((d) => d.contains(document.activeElement)), "the focus is in the question");
	await page.keyboard.press("Escape");
	await ask.waitFor({ state: "hidden" });
	assert.equal(sent, 0);
	await page.getByRole("button", { name: "Stop" }).click();
	await ask.getByRole("button", { name: "Stop" }).click();
	await page.getByText("Stopped", { exact: true }).waitFor();
	assert.equal(sent, 1);
	await close(page);
});

test("a phone needs no sideways scrolling", only, async () => {
	const page = await open({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
	assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), 390);
	await close(page);
});

test("the policy was never broken, and nobody else was asked", only, () => assert.deepEqual(wrong, []));
