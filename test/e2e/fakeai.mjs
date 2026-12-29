// A stand-in for OpenCode's OpenAI-style API: asks for one shell command, then reports what it printed.
import http from "node:http";

http
	.createServer((req, res) => {
		let body = "";
		req.on("data", (d) => (body += d));
		req.on("end", () => {
			if (req.url !== "/openai/v1/chat/completions" || !["Bearer real-company-key", "Bearer real-team-key"].includes(req.headers.authorization)) {
				console.log("refused", req.method, req.url);
				return res.writeHead(401).end();
			}
			const { messages = [], tools = [] } = JSON.parse(body);
			const result = messages.at(-1)?.role === "tool" ? JSON.stringify(messages.at(-1).content) : undefined;
			const bash = tools.some((t) => t.function?.name === "bash");
			console.log("answering", messages.length, "messages, bash:", bash, "result:", result);
			const send = (delta, finish_reason = null) =>
				res.write(`data: ${JSON.stringify({ id: "x", object: "chat.completion.chunk", model: "fake", choices: [{ index: 0, delta, finish_reason }] })}\n\n`);
			res.writeHead(200, { "content-type": "text/event-stream" });
			if (bash && result === undefined) {
				const call = { index: 0, id: "call_1", type: "function", function: { name: "bash", arguments: body.includes("LONG TASK") ? '{"command":"sleep 98765"}' : '{"command":"echo hello-from-$AGENTRUNTIME_INSTANCE"}' } };
				send({ role: "assistant", tool_calls: [call] });
				send({}, "tool_calls");
			} else {
				send({ role: "assistant", content: `The command printed ${result}` });
				send({}, "stop");
			}
			res.end("data: [DONE]\n\n");
		});
	})
	.listen(8000, () => console.log("fake AI listening"));
