// What makes the admin pages quicker to use. Every form works without it, and the server decides everything: this
// file has no rules of its own.
"use strict";
document.documentElement.classList.add("js"); // hides the buttons that are only needed without it

let saves = 0, changes = 0; // what is being sent, and how often anything began or ended: a page asked for before is old
let typed = 0; // when someone last typed
let leaving = false; // for another page

// post sends a form in the background. It never says that something is saved unless the server did.
const post = async (address, body) => {
	saves++, changes++;
	try {
		const answer = await fetch(address, { method: "POST", body, headers: { Accept: "application/json" }, keepalive: true, signal: AbortSignal.timeout(20000) });
		const text = await answer.text();
		if (text.startsWith("{")) return JSON.parse(text);
		return text.includes('class="ask"') ? { page: text } : { error: "Not saved. Reload the page." };
	} catch {
		return { error: "No answer. Reload the page to see what is saved." };
	} finally {
		saves--, changes++;
	}
};

// sign shows "Saving", "Saved" or what went wrong next to a control.
const sign = (at, kind, text) => {
	at.className = "sign " + kind;
	at.replaceChildren(...(kind ? [document.getElementById("sign-" + kind).content.cloneNode(true), text] : []));
};

// notice says something short next to the page, where it covers nothing, and a screen reader says it too.
const notice = (kind, text, link) => {
	const at = document.querySelector(".notice");
	sign(at, kind, text);
	at.className = "notice " + kind;
	if (link) at.append(" ", Object.assign(document.createElement("a"), { href: link, textContent: "Log in" }));
	clearTimeout(at.wait);
	if (kind === "saved") at.wait = setTimeout(notice, 8000, "", "");
};

// question shows the question of a page over this one. It returns false if the page has none.
const question = (page, cancelled) => {
	const form = new DOMParser().parseFromString(page, "text/html").querySelector("form.ask");
	if (!form) return false;
	const box = document.createElement("dialog");
	box.setAttribute("aria-label", form.querySelector("h1").textContent);
	box.append(document.adoptNode(form));
	document.body.append(box);
	form.querySelector(".cancel").addEventListener("click", e => { e.preventDefault(); box.close(); });
	box.addEventListener("close", () => { box.remove(); cancelled?.(); });
	box.showModal();
	form.querySelector(".field input, .cancel").focus();
	return true;
};

// autosave saves the one control of a form when it changes, one request at a time, so the last change wins.
const autosave = form => {
	const control = form.querySelector("select, textarea, [type=checkbox]"), at = form.querySelector(".sign"), kind = form.dataset.auto;
	const get = () => control.type === "checkbox" ? control.checked : control.value;
	const set = value => { control[control.type === "checkbox" ? "checked" : "value"] = value; };
	const given = () => control.type === "checkbox" ? control.defaultChecked : control.dataset.was ?? ([...control.options].find(o => o.defaultSelected) ?? control.options[0]).value;
	let saved = given(), busy = false;
	form.isSaved = () => get() === saved;
	form.refreshed = () => set(saved = given()); // someone else may have changed it
	const save = async () => {
		if (busy) return; // the loop below goes on with what is chosen now
		busy = true;
		while (get() !== saved) {
			const wanted = get();
			sign(at, "saving", "Saving");
			const { done, message, page, error } = await post(form.action, new URLSearchParams(new FormData(form)));
			if (done) {
				saved = wanted;
				if (get() !== saved) continue;
				if (kind === "reload") { // other things on the page belong to it
					if ("live" in document.querySelector("main").dataset) document.dispatchEvent(new Event("refresh"));
					else if (!leaving) return location.replace(form.dataset.page + "?done=" + done); // the page of a form that was refused
				}
				if (done === "reopen") { // says what to do, so it stays, and not in the form: that may leave the list of a key's page
					notice("saved", message);
					clearTimeout(document.querySelector(".notice").wait);
					sign(at, "", "");
					continue;
				}
				sign(at, "saved", "Saved");
				if (kind === "text") document.title = saved + " – AgentRuntime";
				setTimeout(() => { if (at.classList.contains("saved")) sign(at, "", ""); }, 4000);
			} else if (get() === wanted || get() === saved) {
				sign(at, page ? "" : "failed", error ?? "Not saved.");
				if (kind === "text") break; // what was typed stays, to be corrected. Escape brings the old name back.
				if (page && get() !== saved && question(page, () => set(saved))) break;
				set(saved);
			}
		}
		busy = false;
	};
	form.addEventListener("submit", e => { e.preventDefault(); save(); });
	// Where arrow keys change a closed select, they pass others on the way: Enter saves, or leaving the field.
	if (control.matches("select") && !CSS.supports("appearance", "base-select")) {
		let key = "";
		control.addEventListener("keydown", e => {
			key = e.key;
			if (key === "Enter" && !form.isSaved()) { e.preventDefault(); save(); }
		});
		control.addEventListener("pointerdown", () => { key = ""; });
		control.addEventListener("change", () => { if (!key || key === "Enter") save(); });
		control.addEventListener("blur", save);
	} else control.addEventListener("change", save);
	if (kind !== "text") return;
	const fit = () => { if (!CSS.supports("field-sizing", "content")) { control.style.height = 0; control.style.height = control.scrollHeight + "px"; } };
	fit();
	control.addEventListener("input", fit);
	control.addEventListener("keydown", e => {
		if (e.key === "Enter") { e.preventDefault(); control.blur(); }
		if (e.key === "Escape") { set(saved); sign(at, "", ""); fit(); control.blur(); }
	});
	control.addEventListener("blur", save); // again after an error, also when nothing changed since
};

// checked shows at a field whether the server would take it, while someone types.
const checked = form => {
	const inputs = [...form.querySelectorAll("[data-check], [data-min], [data-same]")];
	const touched = new Set();
	const show = (input, message) => { // null: nothing to say yet
		const field = input.closest(".field"), rule = field.querySelector(".rule");
		field.classList.toggle("wrong", !!message);
		field.classList.toggle("good", message === "");
		input.setAttribute("aria-invalid", !!message);
		rule.textContent = message || rule.dataset.rule;
	};
	const other = name => form.elements[name];
	const check = async (input, sending) => {
		const value = input.value, { check, min, max, same, fills } = input.dataset;
		const wrong = input.closest(".field").classList.contains("wrong");
		let message = "";
		if (min && [...value].length < min) message = `Too short: ${[...value].length} of ${min}.`;
		const bytes = new TextEncoder().encode(value).length; // checked here, as a password is sent only with its form
		if (max && bytes > max) message = `Too long: ${bytes} of ${max} bytes.`;
		if (same && value !== other(same).value) message = "The two passwords differ.";
		if (check && value.trim()) {
			const answer = await post("/admin/check", new URLSearchParams({ field: check, value }));
			if (input.value !== value) return; // someone typed on
			if (answer.error) return show(input, null); // the server says it when the form is sent
			message = answer.message;
			if (check === "id") {
				form.querySelector(".old").hidden = !answer.old;
				if (answer.old && other("reuse").checked) message = "";
				offer(input, message && answer.suggest);
			}
			if (fills && !touched.has(other(fills))) { other(fills).value = answer.suggest || ""; check_(other(fills)); }
		}
		if (!value && fills && !touched.has(other(fills))) { other(fills).value = ""; show(other(fills), null); }
		if (!value) return show(input, null);
		// Nobody is told off in the middle of a word: a new mistake shows once the field is left.
		show(input, message && document.activeElement === input && !wrong && !sending ? null : message);
	};
	const check_ = input => { clearTimeout(input.wait); input.wait = setTimeout(check, 250, input); };
	const offer = (input, id) => {
		input.closest(".field").querySelector(".rule + button")?.remove();
		if (!id) return;
		const use = Object.assign(document.createElement("button"), { type: "button", className: "use", textContent: "Use " + id });
		use.addEventListener("click", () => { input.value = id; touched.add(input); input.focus(); use.remove(); check(input); });
		input.closest(".field").querySelector(".rule").after(use);
	};
	other("reuse")?.addEventListener("change", () => check(other("id")));
	let sending = false; // a double click sends once
	const maySend = () => { sending = false; };
	addEventListener("pageshow", maySend); // the Back button may bring the page back as it was left
	form.addEventListener("submit", async e => {
		e.preventDefault(); // a mistake that shows already need not cost anyone the password they typed
		if (sending) return;
		sending = true;
		await Promise.all(inputs.map(input => { clearTimeout(input.wait); return check(input, true); }));
		const wrong = form.querySelector(".wrong input");
		if (wrong) return maySend(), wrong.focus();
		form.submit();
		setTimeout(maySend, 20000); // if someone stopped it
	});
	for (const input of inputs) {
		if (input.value) touched.add(input);
		input.addEventListener("input", () => {
			if (input.value) touched.add(input); else touched.delete(input);
			check_(input);
			for (const o of inputs) if (o.dataset.same === input.name && o.value) check_(o);
		});
		input.addEventListener("blur", () => { clearTimeout(input.wait); check(input); });
	}
};

// combobox gives a field with a list of its own a better one: with the name and the user name or ID, by keyboard, and
// read out. What is picked is sent as the ID, so two people with one name are no problem.
const combobox = input => {
	const { name, list } = input, make = (tag, more) => Object.assign(document.createElement(tag), more);
	const box = make("ul", { id: "l-" + name, className: "options", role: "listbox", ariaLabel: input.ariaLabel, hidden: true });
	const picked = make("input", { type: "hidden", name, disabled: true });
	let at = -1;
	input.removeAttribute("list");
	Object.assign(input, { role: "combobox", ariaAutoComplete: "list", ariaExpanded: "false" }).setAttribute("aria-controls", box.id);
	input.after(picked, box);
	const close = () => { box.hidden = true; input.ariaExpanded = "false"; input.removeAttribute("aria-activedescendant"); };
	const go = to => {
		const all = [...box.querySelectorAll("[data-id]")];
		at = all.length ? (to + all.length) % all.length : -1;
		all.forEach((o, n) => { o.ariaSelected = String(n === at); });
		if (at < 0) return input.removeAttribute("aria-activedescendant");
		input.setAttribute("aria-activedescendant", all[at].id);
		all[at].scrollIntoView({ block: "nearest" });
	};
	const marked = (text, part) => { // the text with the part that matches in a mark
		const from = part ? text.toLowerCase().indexOf(part) : -1;
		return from < 0 ? [text] : [text.slice(0, from), make("mark", { textContent: text.slice(from, from + part.length) }), text.slice(from + part.length)];
	};
	const open = () => {
		const all = [...list.options], chosen = !picked.disabled && all.find(o => o.value === picked.value); // then everyone is shown
		const part = chosen ? "" : input.value.trim().toLowerCase();
		const hits = all.filter(o => (o.text + "\n" + o.value).toLowerCase().includes(part)).slice(0, 50);
		if (chosen && !hits.includes(chosen)) hits.unshift(chosen);
		box.replaceChildren(...hits.map((o, n) => {
			const row = make("li", { id: box.id + n, role: "option" }), id = make("small");
			row.dataset.id = o.value;
			id.append(...marked(o.value, part));
			row.append(make("span"), " ", id);
			row.firstChild.append(...marked(o.text, part));
			return row;
		}));
		if (!hits.length) box.append(make("li", { role: "option", ariaDisabled: "true", className: "none", textContent: "Nothing found" }));
		box.hidden = false;
		input.ariaExpanded = "true";
		go(chosen ? hits.indexOf(chosen) : 0);
	};
	const pick = row => {
		const shown = row.firstChild.textContent, { id } = row.dataset;
		input.value = shown === id ? id : `${shown} (${id})`;
		input.removeAttribute("name");
		picked.value = id;
		picked.disabled = false;
		close();
	};
	input.addEventListener("input", () => { input.name = name; picked.disabled = true; open(); });
	input.addEventListener("click", () => { if (box.hidden) open(); });
	input.addEventListener("blur", close);
	input.addEventListener("keydown", e => {
		const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
		if (step) box.hidden ? open() : go(at + step);
		else if (box.hidden || !["Enter", "Escape"].includes(e.key)) return;
		else if (e.key === "Escape") close();
		else if (at >= 0) pick(box.children[at]);
		e.preventDefault();
	});
	box.addEventListener("mousedown", e => e.preventDefault()); // the field keeps the focus
	box.addEventListener("click", e => { const row = e.target.closest("[data-id]"); if (row) pick(row); });
};

// localTimes changes times from UTC to the reader's time zone.
const localTimes = root => root.querySelectorAll("time").forEach(t => {
	const at = new Date(t.dateTime), { show } = t.dataset;
	t.title = at.toLocaleString("sv") + " your time"; // Swedish, as that is year-month-day
	if (show) t.firstChild.data = show === "clock" ? at.toLocaleString("sv") : show === "date" ? at.toLocaleDateString("sv") : at.toLocaleDateString("en-GB", { day: "numeric", month: "short" });
});

// The page keeps itself up to date: it asks for itself again, compares the server's two answers, and changes only what
// differs. So whatever people or this script did to the rest stays. twin leads from a node of an answer to the one shown.
const twin = new WeakMap();
const pair = (answer, shown) => { twin.set(answer, shown); answer.childNodes.forEach((n, i) => pair(n, shown.childNodes[i])); };
const same = n => n.nodeName + (n.id || (/^(TR|LI)$/.test(n.nodeName) && n.querySelector(".name a, :scope > a")?.getAttribute("href")) || "");
const update = (was, now, added) => {
	const shown = twin.get(was);
	twin.set(now, shown);
	if (now.nodeType !== Node.ELEMENT_NODE) { if (was.data !== now.data) shown.data = now.data; return; }
	for (const { name } of was.attributes) if (!now.hasAttribute(name)) shown.removeAttribute(name);
	for (const { name, value } of now.attributes) if (was.getAttribute(name) !== value) shown.setAttribute(name, value);
	const left = [...was.childNodes], moved = left.map(same).join() !== [...now.childNodes].map(same).join();
	let before = null;
	for (const n of now.childNodes) {
		const at = left.findIndex(o => same(o) === same(n));
		if (at >= 0) update(left.splice(at, 1)[0], n, added);
		else { pair(n, document.importNode(n, true)); added.push(twin.get(n)); }
		const next = before ? before.nextSibling : shown.firstChild;
		before = twin.get(n);
		if (moved && next !== before) shown.insertBefore(before, next);
	}
	left.forEach(o => twin.get(o).remove());
};
const live = main => {
	let was = main.cloneNode(true), at = Date.now(), asking = false, busy = 0; // since when something is going on
	pair(was, main);
	const ended = row => { // says how an action went, if it is over
		const text = row?.dataset.ended;
		if (text) notice(text.endsWith("failed") ? "failed" : "saved", text);
		return !!text;
	};
	const refresh = async () => {
		const began = changes, answer = await fetch(location.href, { headers: { "X-Refresh": "1" }, signal: AbortSignal.timeout(10000) }).catch(() => null);
		if (answer?.status === 401 || answer?.status === 404) { // 404 is the same for everyone who may not see it
			const gone = await fetch("/admin/help").then(help => help.ok, () => true);
			notice("failed", gone ? "This is not there any more." : "You are logged out. This page is old.", gone ? "" : "/");
			return true;
		}
		const page = answer?.ok && new DOMParser().parseFromString(await answer.text(), "text/html"), now = page && page.querySelector("main");
		if (!now) return notice("failed", "No answer. The numbers may be old.");
		if (document.querySelector(".notice").textContent.startsWith("No answer")) notice("", "");
		if (changes !== began || inUse()) return;
		const focus = document.activeElement, added = [], untouched = [...main.querySelectorAll("form[data-auto]")].filter(f => f.isSaved());
		update(was, now, added);
		added.filter(n => n.nodeType === Node.ELEMENT_NODE).forEach(enhance);
		untouched.forEach(f => f.refreshed());
		localTimes(main);
		// What had the focus may be gone, such as the row of an instance that got another key.
		if (focus !== document.activeElement) (focus.isConnected ? focus : main.querySelector("[role=combobox]"))?.focus({ preventScroll: true });
		document.title = page.title;
		now.querySelectorAll("tr[data-ended]").forEach(row => { if (was.querySelector("#" + row.id)?.dataset.ended === "") ended(row); });
		was = now;
	};
	document.addEventListener("refresh", () => { at = 0; });
	const inUse = () => document.hidden || saves || Date.now() - typed < 5000 ||
		document.querySelector("dialog[open], details.menu[open], details.info[open], [aria-expanded=true]") || CSS.supports("selector(select:open)") && document.querySelector("select:open");
	const timer = setInterval(async () => {
		busy = main.querySelector(".state.busy") && (busy || Date.now());
		if (asking || inUse() || Date.now() - at < (!busy ? 15000 : Date.now() - busy < 60000 ? 2000 : 10000)) return; // a backup may take an hour
		asking = true;
		if (await refresh().catch(() => false)) clearInterval(timer);
		asking = false;
		at = Date.now();
	}, 500);
	return ended;
};

const enhance = root => {
	const all = selector => [...(root.matches?.(selector) ? [root] : []), ...root.querySelectorAll(selector)];
	all("form[data-auto]").forEach(autosave);
	all("form[data-checked]").forEach(checked);
	all("input[list]").forEach(combobox);
};

const start = () => {
	const main = document.querySelector("main"), done = document.querySelector(".done.short"), started = /[?&]done=started/.test(location.search);
	const ended = "live" in main.dataset && live(main);
	enhance(document);
	localTimes(document);
	document.addEventListener("input", e => { if (e.target.matches("input:not([type=checkbox]), textarea")) typed = Date.now(); });
	addEventListener("beforeunload", () => { leaving = true; });
	if (done) {
		history.replaceState(null, "", location.pathname + location.search.replace(/[?&]done=\w+/, ""));
		if (!(started && ended && ended(main.querySelector("tr[data-ended]")))) notice("saved", done.textContent);
	}
	let opening = false; // a question is on its way: a double click asks once
	document.addEventListener("click", async e => {
		const inside = e.target.closest("details.menu, details.info");
		document.querySelectorAll("details.menu[open], details.info[open]").forEach(d => { if (d !== inside) d.open = false; });
		if (inside && e.target.closest("a")) inside.open = false;
		const link = e.target.closest("a[data-ask]");
		if (!link || e.ctrlKey || e.metaKey || e.shiftKey) return;
		e.preventDefault();
		if (opening) return;
		opening = true;
		const page = await fetch(link.href).then(answer => answer.ok ? answer.text() : "", () => "");
		if (!question(page, () => (inside?.querySelector("summary") ?? link).focus())) location.assign(link.href);
		opening = false;
	});
	document.addEventListener("keydown", e => {
		const open = e.key === "Escape" && document.querySelector("details.menu[open], details.info[open]");
		if (open) { open.open = false; open.querySelector("summary").focus(); }
	});
};
document.addEventListener("DOMContentLoaded", start);
