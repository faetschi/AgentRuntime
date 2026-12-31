// What makes the admin pages quicker to use. Every form works without it, and the server decides everything: this
// file has no rules of its own.
"use strict";
document.documentElement.classList.add("js"); // hides the buttons that are only needed without it

// post sends a form in the background. It never says that something is saved unless the server did.
const post = async (address, body) => {
	try {
		const answer = await fetch(address, { method: "POST", body, headers: { Accept: "application/json" }, keepalive: true, signal: AbortSignal.timeout(20000) });
		const text = await answer.text();
		if (text.startsWith("{")) return JSON.parse(text);
		return text.includes('class="ask"') ? { page: text } : { error: "Not saved. Reload the page." };
	} catch {
		return { error: "No answer. Reload the page to see what is saved." };
	}
};

// sign shows "Saving", "Saved" or what went wrong next to a control.
const sign = (at, kind, text) => {
	at.className = "sign " + kind;
	at.replaceChildren(...(kind ? [document.getElementById("sign-" + kind).content.cloneNode(true), text] : []));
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
	let saved = control.dataset.was ?? get(), busy = false;
	const save = async () => {
		if (busy) return; // the loop below goes on with what is chosen now
		busy = true;
		while (get() !== saved) {
			const wanted = get();
			sign(at, "saving", "Saving");
			const { done, page, error } = await post(form.action, new URLSearchParams(new FormData(form)));
			if (done) {
				saved = wanted;
				if (get() !== saved) continue;
				if (kind === "reload") return location.replace(location.pathname + "?done=" + done);
				sign(at, "saved", "Saved");
				if (kind === "text") document.title = saved + " – AgentRuntime";
				setTimeout(() => { if (at.classList.contains("saved")) sign(at, "", ""); }, 4000);
			} else if (get() === wanted) {
				sign(at, page ? "" : "failed", error ?? "Not saved.");
				if (kind === "text") break; // what was typed stays, to be corrected. Escape brings the old name back.
				if (page && question(page, () => set(saved))) break;
				set(saved);
			}
		}
		busy = false;
	};
	form.addEventListener("submit", e => { e.preventDefault(); save(); });
	control.addEventListener("change", save);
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
	form.addEventListener("submit", async e => {
		e.preventDefault(); // a mistake that shows already need not cost anyone the password they typed
		await Promise.all(inputs.map(input => { clearTimeout(input.wait); return check(input, true); }));
		const wrong = form.querySelector(".wrong input");
		if (wrong) wrong.focus(); else form.submit();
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

const start = () => {
	document.querySelectorAll("form[data-auto]").forEach(autosave);
	document.querySelectorAll("form[data-checked]").forEach(checked);
	document.addEventListener("click", async e => {
		const inside = e.target.closest("details.menu, details.info");
		document.querySelectorAll("details.menu[open], details.info[open]").forEach(d => { if (d !== inside) d.open = false; });
		const link = e.target.closest("a[data-ask]");
		if (!link || e.ctrlKey || e.metaKey || e.shiftKey) return;
		e.preventDefault();
		const page = await fetch(link.href).then(answer => answer.ok ? answer.text() : "", () => "");
		if (inside) inside.open = false;
		if (!question(page, () => link.focus())) location.assign(link.href);
	});
	document.addEventListener("keydown", e => {
		const open = e.key === "Escape" && document.querySelector("details.menu[open], details.info[open]");
		if (open) { open.open = false; open.querySelector("summary").focus(); }
	});
};
document.addEventListener("DOMContentLoaded", start);
