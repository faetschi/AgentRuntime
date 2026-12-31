const time = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit" });
const day = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short" });

/** A moment in the reader's own time zone: 08:12, yesterday 18:02, 29 Dec 16:20. */
export function clock(at: string, now = new Date()) {
	const d = new Date(at);
	const yesterday = new Date(now);
	yesterday.setDate(now.getDate() - 1);
	if (d.toDateString() === now.toDateString()) return time.format(d);
	if (d.toDateString() === yesterday.toDateString()) return `yesterday ${time.format(d)}`;
	return `${day.format(d)} ${time.format(d)}`;
}

/** How long ago, as long as that is easier to read than the time. */
export function ago(at: string, now = new Date()) {
	const minutes = Math.floor((now.getTime() - new Date(at).getTime()) / 60_000);
	if (minutes < 1) return "just now";
	return minutes < 60 ? `${minutes} min ago` : clock(at, now);
}

/** The day a budget starts again. The gateway counts days in UTC. */
export const resetDay = (at: string) => new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", timeZone: "UTC" }).format(new Date(at));

/** "1.6 GB" of "4.0 GB" is 1.6 of 4 GB. */
export const short = (text: string, limit: string): [string, string] => [limit ? text.replace(/ GB$/, "") : text, limit.replace(".0 ", " ")];

const providers: Record<string, string> = { anthropic: "Anthropic", opencode: "OpenCode Zen", "opencode-go": "OpenCode Go", gateway: "AI gateway" };
export const provider = (name: string) => providers[name] ?? name;

const periods: Record<string, string> = { "1d": "Daily", "1w": "Weekly", "1M": "Monthly", "1Q": "Quarterly", "1Y": "Yearly", never: "Once" };
export const period = (p: string) => periods[p] ?? (p && `Every ${p}`);
