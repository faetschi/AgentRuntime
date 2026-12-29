// A stand-in for the AI providers, in all four API styles: asks for one shell command, then reports what it printed.
// Its certificate is from an authority only deploy/ca makes known.
import https from "node:https";

const keys = ["real-company-key", "real-team-key", "real-provider-key"];

const pem = (name) => Buffer.from(process.env[name], "base64");

https
	.createServer({ cert: pem("FAKEAI_CERT"), key: pem("FAKEAI_KEY") }, (req, res) => {
		let raw = "";
		req.on("data", (d) => (raw += d));
		req.on("end", () => {
			const path = req.url.split("?")[0];
			if (req.method === "GET" && path.endsWith("/models")) return res.writeHead(200, { "content-type": "application/json" }).end('{"object":"list","data":[]}');
			const style = path.endsWith("/v1/messages") ? "anthropic" : path.endsWith("/chat/completions") ? "chat" : path.endsWith("/responses") ? "responses" : /\/models\/[^/]+:/.test(path) ? "google" : "";
			const auth = [req.headers.authorization?.replace("Bearer ", ""), req.headers["x-api-key"], req.headers["x-goog-api-key"]];
			if (!style || !auth.some((a) => keys.includes(a))) {
				console.log("refused", req.method, req.url);
				return res.writeHead(401).end();
			}
			const q = JSON.parse(raw);
			const model = q.model ?? path.match(/models\/([^:]+)/)?.[1];
			const last = JSON.stringify((q.messages ?? q.input ?? q.contents ?? []).at?.(-1) ?? "");
			const result = /tool_result|function_call_output|functionResponse|"role":"tool"/.test(last) ? last : undefined;
			const bash = (q.tools ?? []).some((t) => [t.name, t.function?.name, ...(t.functionDeclarations ?? []).map((f) => f.name)].includes("bash"));
			const call = bash && result === undefined;
			console.log("answering", style, model, "tool call:", call);
			const input = { command: raw.includes("LONG TASK") ? "sleep 98765" : "echo hello-from-$AGENTRUNTIME_INSTANCE" };
			const args = JSON.stringify(input);
			const text = `The command printed ${result}`;
			res.writeHead(200, { "content-type": "text/event-stream" });
			const send = (data, event) => res.write((event ? `event: ${event}\n` : "") + `data: ${JSON.stringify(data)}\n\n`);
			if (style === "anthropic") {
				const ev = (type, d) => send({ type, ...d }, type);
				const usage = { input_tokens: 100, cache_read_input_tokens: 300, output_tokens: 1 };
				ev("message_start", { message: { id: "msg_1", type: "message", role: "assistant", model, content: [], stop_reason: null, usage } });
				ev("content_block_start", { index: 0, content_block: call ? { type: "tool_use", id: "toolu_1", name: "bash", input: {} } : { type: "text", text: "" } });
				ev("content_block_delta", { index: 0, delta: call ? { type: "input_json_delta", partial_json: args } : { type: "text_delta", text } });
				ev("content_block_stop", { index: 0 });
				ev("message_delta", { delta: { stop_reason: call ? "tool_use" : "end_turn" }, usage: { output_tokens: 42 } });
				ev("message_stop", {});
			} else if (style === "chat") {
				const chunk = (choices, usage) => send({ id: "x", object: "chat.completion.chunk", model, choices, usage });
				const delta = call ? { role: "assistant", tool_calls: [{ index: 0, id: "call_1", type: "function", function: { name: "bash", arguments: args } }] } : { role: "assistant", content: text };
				chunk([{ index: 0, delta, finish_reason: null }]);
				chunk([{ index: 0, delta: {}, finish_reason: call ? "tool_calls" : "stop" }]);
				if (q.stream_options?.include_usage) chunk([], { prompt_tokens: 400, completion_tokens: 42, total_tokens: 442 });
				res.write("data: [DONE]\n\n");
			} else if (style === "responses") {
				const item = call
					? { type: "function_call", id: "fc_1", call_id: "call_1", name: "bash", arguments: args, status: "completed" }
					: { type: "message", id: "msg_1", role: "assistant", status: "completed", content: [{ type: "output_text", text, annotations: [] }] };
				const response = { id: "resp_1", object: "response", model, status: "completed", output: [item], usage: { input_tokens: 400, output_tokens: 42, total_tokens: 442 } };
				let n = 0;
				const ev = (type, d) => send({ type, sequence_number: n++, output_index: 0, ...d }, type);
				ev("response.created", { response: { ...response, status: "in_progress", output: [], usage: null } });
				ev("response.output_item.added", { item: call ? { ...item, arguments: "" } : { ...item, content: [] } });
				if (call) ev("response.function_call_arguments.delta", { item_id: "fc_1", delta: args });
				else {
					ev("response.content_part.added", { item_id: "msg_1", content_index: 0, part: { type: "output_text", text: "", annotations: [] } });
					ev("response.output_text.delta", { item_id: "msg_1", content_index: 0, delta: text });
				}
				ev("response.output_item.done", { item });
				ev("response.completed", { response });
			} else {
				const part = call ? { functionCall: { name: "bash", args: input }, thoughtSignature: "c2ln" } : { text };
				send({ candidates: [{ content: { role: "model", parts: [part] }, finishReason: "STOP", index: 0 }], usageMetadata: { promptTokenCount: 400, candidatesTokenCount: 42, totalTokenCount: 442 }, modelVersion: model });
			}
			res.end();
		});
	})
	.listen(8000, () => console.log("fake AI listening"));
