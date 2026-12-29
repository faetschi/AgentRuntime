// A stand-in for a company proxy: the only way out of the test's networks. It wants a password.
import http from "node:http";
import net from "node:net";

const want = `Basic ${btoa("e2e:proxy-password")}`;
const refuse = (req, end) => {
	if (req.headers["proxy-authorization"] === want) return false;
	console.log("refused", req.method, req.url);
	return end(), true;
};

http
	.createServer((req, res) => {
		if (refuse(req, () => res.writeHead(407).end())) return;
		console.log("proxied", req.method, new URL(req.url).host);
		const { "proxy-authorization": _, ...headers } = req.headers;
		req.pipe(http.request(req.url, { method: req.method, headers }, (up) => up.pipe(res.writeHead(up.statusCode, up.headers))).on("error", () => res.writeHead(502).end()));
	})
	.on("connect", (req, down, head) => {
		down.on("error", () => {});
		if (refuse(req, () => down.end("HTTP/1.1 407 Proxy Authentication Required\r\n\r\n"))) return;
		console.log("proxied", req.method, req.url);
		const { hostname, port } = new URL(`tcp://${req.url}`);
		const up = net.connect({ host: hostname, port, allowHalfOpen: true }, () => {
			down.write("HTTP/1.1 200 Connection established\r\n\r\n");
			up.write(head);
			up.pipe(down).pipe(up);
		});
		up.on("error", () => down.destroy());
	})
	.listen(3128, () => console.log("company proxy listening"));
