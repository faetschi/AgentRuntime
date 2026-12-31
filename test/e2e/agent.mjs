// One agent turn inside a running instance, without a browser. PI_TOKEN is a Pi Roam sign-in token, WANT the text the
// answer must contain, MODEL and PROVIDER a model to use instead of OpenCode's, PLACE the workspace to
// work in instead of the top. With WANT=role it only prints whether the token's person is an admin of the instance. No static imports, so that `docker exec -i ... node -` can run it from stdin.
(async () => {
	const { PI_TOKEN, WANT } = process.env;
	if (!PI_TOKEN || !WANT) throw new Error("set PI_TOKEN and WANT");

	const modules = "/opt/pi-roam/node_modules";
	const pi = `${modules}/@earendil-works/pi-roam`;
	const v1 = await import(`${pi}/dist/src/api/v1/index.js`);
	const sessions = await import(`${pi}/dist/plugins/sessions/contract.js`);
	const providers = await import(`${pi}/dist/plugins/providers/contract.js`);
	const catalog = await import(`${modules}/@earendil-works/pi-ai/dist/providers/opencode.models.js`);
	const chord = await import(`${modules}/@earendil-works/chord/dist/index.js`);
	const { WebSocket } = await import(`${modules}/ws/wrapper.mjs`);
	const ctx = v1.BACKGROUND_CONTEXT;

	let got = "nothing yet";
	setTimeout(() => {
		console.log(`no answer containing ${JSON.stringify(WANT)} within 90 s; got: ${got}`);
		process.exit(1);
	}, 90_000);

	const host = "pi.agentruntime.internal";
	const socket = new WebSocket("ws://127.0.0.1:8799/chord", ["pi-roam", `pi.token.${PI_TOKEN}`], {
		headers: { host, origin: `https://${host}` },
	});
	const client = chord.createHost({ onError: (error) => console.error(error) });
	// Listening before "open", as the page does: Pi Roam's hello can arrive with it and would be lost.
	client.connect(chord.webSocketLink(socket), { principal: { kind: "server" } }, ctx);
	await new Promise((resolve, reject) => socket.once("open", resolve).once("error", reject));
	socket.once("close", () => {
		console.log(`Pi Roam closed the connection; got: ${got}`);
		process.exit(1);
	});
	await client.load([], ctx);

	const root = await client.get(v1.Workspace, { workspace: process.env.PLACE ?? v1.PI_WORKSPACE }, ctx);
	await v1.until(root.info, (info) => info.present, ctx);
	if (WANT === "role") {
		console.log(v1.withTicks(root, "share") === undefined ? "member" : "admin");
		process.exit(0);
	}
	const offered = await client.get(providers.SessionModels, { workspace: root.info.value.workspace, agents: "new" }, ctx);
	let [provider] = await v1.until(offered.providers, (ids) => ids.length > 0, ctx);
	// A session made without a model has none. MODEL and PROVIDER (its name in Pi Roam) pick one.
	let id = process.env.MODEL;
	if (id) {
		const listed = await v1.until(offered.listed, (list) => {
			got = "providers " + (list?.rows ?? []).map((row) => row.name).join(", ");
			return list?.rows.some((row) => row.name === process.env.PROVIDER);
		}, ctx);
		provider = listed.rows.find((row) => row.name === process.env.PROVIDER).provider;
	} else {
		id = Object.values(catalog.OPENCODE_MODELS).find((m) => m.api === "openai-completions").id;
	}
	const { workspace } = await v1.withTicks(root, "make").makeWorkspace(
		{ kind: sessions.SessionWorkspace.name, name: "e2e", input: { model: { provider, model: id, thinking: "off" } } },
		ctx,
	);
	const talk = await client.get(sessions.AgentConversation, { session: v1.sessionOf(workspace), conversation: "1" }, ctx);
	await v1
		.withTicks(talk, "send")
		.submit({ parts: [process.env.PROMPT ?? "Run the check command."], whenBusy: "followUp", requestId: "e2e" }, ctx);

	await v1.until(
		talk.view,
		(view) => {
			const live = view?.docs["pi.live"];
			const answer = (view?.entries ?? [])
				.flatMap((entry) => entry.model ?? [])
				.filter((message) => message.role === "assistant")
				.flatMap((message) => message.content)
				.filter((part) => part.type === "text")
				.map((part) => part.text)
				.join(" ");
			got = JSON.stringify(live?.runFailure ?? answer);
			if (live?.runFailure) throw new Error(`the run failed: ${got}`);
			return !live?.run && answer.includes(WANT);
		},
		ctx,
	);
	console.log(got);
	process.exit(0);
})().catch((error) => {
	console.log(`agent check failed: ${error.stack ?? error}`);
	process.exit(1);
});
