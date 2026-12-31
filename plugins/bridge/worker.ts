// Pi Roam keeps an idle session's process for five minutes. Here that would hold one of the server's few running places
// after everyone has left, so it goes sooner. What counts as idle is Pi Roam's own rule (its runner plugin): nothing
// held, called or scheduled, and no work counted as busy, like an agent's run. The next visit starts it again.

import { writeFileSync } from "node:fs";
import { contribute, defineFacet, untilAborted } from "@earendil-works/pi-roam/v1";
import { WorkerBusy, WorkerRuntime } from "@earendil-works/pi-roam/v1/worker";
import { bridgePlugin } from "./plugin.ts";

const IDLE_MS = 30_000;

export default defineFacet((host) => {
	// Linux never kills Pi Roam's server for memory, and this process would inherit that. After people's programs, it may go.
	try {
		writeFileSync("/proc/self/oom_score_adj", "0");
	} catch {} // not on Linux

	contribute(host, bridgePlugin.id("idle"), (self) => {
		const runtime = self.registry(WorkerRuntime);
		const busy = self.registry(WorkerBusy);
		self.onLive(async (ctx) => {
			const { host: worker, close } = runtime.value;
			const idle = () => {
				const { references, calls, jobs, lingering } = worker.activity.value;
				return !runtime.value.ending && references + calls + jobs + lingering === 0 && busy.value === 0;
			};
			let timer: ReturnType<typeof setTimeout> | undefined;
			const check = () => {
				clearTimeout(timer);
				timer = idle() ? setTimeout(() => (idle() ? close() : check()), IDLE_MS) : undefined;
			};
			const stops: (() => Promise<unknown>)[] = [];
			try {
				const activity = await worker.activity.watch(ctx);
				stops.push(() => activity.stop());
				const counts = await busy.watch(ctx);
				stops.push(() => counts.stop());
				activity.start(async () => check());
				counts.start(async () => check());
				check();
				await untilAborted(ctx);
			} finally {
				clearTimeout(timer);
				for (const stop of stops) await stop();
			}
		});
	});
});
