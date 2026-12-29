// A stand-in for OpenCode's OpenAI-style API with tasks that last: it asks for one shell command that takes
// TASK_SECONDS, then streams an answer quoting what the command printed.
import http from "node:http";

const seconds = Number(process.env.TASK_SECONDS ?? 10);

http
	.createServer((req, res) => {
		let body = "";
		req.on("data", (d) => (body += d));
		req.on("end", () => {
			if (req.url !== "/openai/v1/chat/completions" || req.headers.authorization !== "Bearer real-company-key") {
				return res.writeHead(401).end();
			}
			const { messages = [], tools = [] } = JSON.parse(body);
			const last = messages.at(-1);
			const result = last?.role === "tool" ? JSON.stringify(last.content) : undefined;
			const task = JSON.stringify(messages.findLast((m) => m.role === "user")?.content ?? "").match(/TASK-[\w-]+/)?.[0];
			const send = (delta, finish_reason = null) =>
				res.write(`data: ${JSON.stringify({ id: "x", object: "chat.completion.chunk", model: "fake", choices: [{ index: 0, delta, finish_reason }] })}\n\n`);
			res.writeHead(200, { "content-type": "text/event-stream" });
			if (task && result === undefined && tools.some((t) => t.function?.name === "bash")) {
				const call = { index: 0, id: `call_${task}_${messages.length}`, type: "function", function: { name: "bash", arguments: JSON.stringify({ command: `sleep ${seconds}; echo done-${task}` }) } };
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
