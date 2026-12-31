import { SIGN_IN_STORAGE } from "@earendil-works/pi-roam/v1";

/** Posts the note from the address fragment, keeps the sign-in token as Pi Roam's own pages do, and opens Pi Roam. */
export function signInPage(nonce: string): string {
	return `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Signing in</title>
<link rel="stylesheet" href="/tokens.css">
<p id="status">Signing in…</p>
<script nonce="${nonce}">
(async () => {
	const note = location.hash.slice(1);
	history.replaceState(null, "", location.pathname);
	const headers = { "content-type": "application/json" };
	const kept = localStorage.getItem(${JSON.stringify(SIGN_IN_STORAGE)});
	if (kept) headers.authorization = "Bearer " + kept;
	const post = () => fetch(location.pathname, { method: "POST", headers, body: JSON.stringify({ note }) });
	try {
		let answer = await post();
		if (answer.status === 401 && headers.authorization) { delete headers.authorization; answer = await post(); }
		if (!answer.ok) throw new Error(String(answer.status));
		const { token, open } = await answer.json();
		if (token) localStorage.setItem(${JSON.stringify(SIGN_IN_STORAGE)}, token);
		location.replace(open ?? "/");
	} catch {
		document.getElementById("status").textContent = "This sign-in link no longer works. Open the instance from AgentRuntime again.";
	}
})();
</script>
</html>`;
}
