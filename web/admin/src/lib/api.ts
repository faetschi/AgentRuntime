import { useCallback, useEffect, useRef, useState } from "react";

// The types of internal/edge/api.go.
export type Level = "" | "near" | "over";
export type Amount = { text: string; limit: string; percent: number; level: Level };
export type Person = { name: string; display: string; disabled: boolean };
export type Member = Person & { admin: boolean; warnings: string[] | null };
export type Job = { id: number; action: string; state: "waiting" | "running" | "done" | "failed"; message: string; by: string; at: string };
export type Budget = {
	unknown: boolean;
	spent: string;
	limit: string;
	percent: number;
	word: string;
	over: boolean;
	period: string;
	resets: string;
	expected: boolean;
	partial: boolean;
};
export type Instance = {
	me: string;
	id: string;
	name: string;
	address: string;
	state: "running" | "stopped" | "unknown";
	keepRunning: boolean;
	idle: string;
	busy: boolean;
	lamp: "running" | "stopped" | "busy" | "warn" | "failed" | "unknown";
	word: string;
	members: Member[];
	others: Person[];
	jobs: Job[];
	failed: Job[];
	measured: boolean;
	memory: Amount | null;
	answeredAt: string;
	startedAt: string;
	outOfMemory: string;
	disk: Amount;
	tmp: Amount | null;
	diskEnforced: string;
	diskMeasured: string;
	keysDown: boolean;
	key: string;
	keys: { name: string; provider: string }[] | null;
	budget: Budget | null;
};

/** What became of a change: done, refused, or a question to say yes to first. */
export type Outcome = { done?: string; error?: string; ask?: string[] };

/** Sends a change. It says "done" only if the server did. */
export async function send(address: string, form: Record<string, string> = {}): Promise<Outcome> {
	try {
		const answer = await fetch(address, { method: "POST", body: new URLSearchParams(form), signal: AbortSignal.timeout(20_000) });
		if (answer.headers.get("Content-Type") === "application/json") return await answer.json();
		return { error: answer.status === 404 ? "Not done. It is gone, or you are logged out. Reload the page." : "Not done. Try again in a moment." };
	} catch {
		return { error: "No answer, so it is not known if this was done. Reload the page to see." };
	}
}

/** The instance as the server last told it. `lost` is true while it does not answer. */
export function useInstance(id: string) {
	const [data, setData] = useState<Instance>();
	const [lost, setLost] = useState(false);
	const asked = useRef(0);
	const shown = useRef(0);

	const reload = useCallback(async () => {
		const turn = ++asked.current;
		try {
			const answer = await fetch(`/admin/api/instances/${id}`, { signal: AbortSignal.timeout(15_000) });
			if (answer.status === 404) location.reload(); // the server's page says why
			if (!answer.ok) throw new Error(answer.statusText);
			const next: Instance = await answer.json();
			if (turn < shown.current) return; // a newer answer was faster
			shown.current = turn;
			setData(next);
			setLost(false);
		} catch {
			if (turn === asked.current) setLost(true);
		}
	}, [id]);

	useEffect(() => {
		reload();
	}, [reload]);

	const busy = data?.busy;
	useEffect(() => {
		const look = () => document.hidden || reload();
		const timer = setInterval(look, busy ? 2_000 : 15_000);
		document.addEventListener("visibilitychange", look);
		return () => {
			clearInterval(timer);
			document.removeEventListener("visibilitychange", look);
		};
	}, [reload, busy]);

	return { data, lost, reload };
}

export type Sign = { kind: "saving" | "saved" | "failed"; text: string };

/**
 * Saves one control when it changes, one request at a time, so the last change wins. It shows what was chosen while
 * that is being saved, and otherwise what the server has: after an error the old value is back.
 */
export function useSave<T>(value: T, change: (value: T, confirmed: boolean) => Promise<Outcome>, reload: () => Promise<void>) {
	const [pending, setPending] = useState<{ value: T }>();
	const [sign, setSign] = useState<Sign>();
	const [ask, setAsk] = useState<string[]>();
	const wanted = useRef(value);
	const busy = useRef(false);

	useEffect(() => {
		if (sign?.kind !== "saved") return;
		const timer = setTimeout(() => setSign(undefined), 4_000);
		return () => clearTimeout(timer);
	}, [sign]);

	const save = async (next: T, confirmed = false): Promise<Outcome> => {
		wanted.current = next;
		setPending({ value: next });
		if (busy.current) return {}; // the loop below goes on with it
		busy.current = true;
		setSign({ kind: "saving", text: "Saving" });
		let sent: T;
		let outcome: Outcome;
		do {
			sent = wanted.current;
			outcome = await change(sent, confirmed);
			await reload();
		} while (wanted.current !== sent);
		busy.current = false;
		setPending(undefined);
		if (outcome.ask) {
			setSign(undefined);
			setAsk(outcome.ask);
		} else {
			setSign(outcome.done ? { kind: "saved", text: "Saved" } : { kind: "failed", text: outcome.error || "Not saved." });
		}
		return outcome;
	};
	return { shown: pending ? pending.value : value, sign, setSign, save, ask, setAsk };
}
