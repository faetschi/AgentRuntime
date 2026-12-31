import {
	ArrowLeftIcon,
	CheckIcon,
	CircleAlertIcon,
	CopyIcon,
	EllipsisIcon,
	HardDriveDownloadIcon,
	HistoryIcon,
	KeyRoundIcon,
	LoaderCircleIcon,
	PencilIcon,
	RefreshCwIcon,
	ScrollTextIcon,
	SquareIcon,
	Trash2Icon,
	TriangleAlertIcon,
	UserMinusIcon,
	UserPlusIcon,
	UserXIcon,
} from "lucide-react";
import * as React from "react";
import { Ask } from "../components/ask";
import { Frame } from "../components/frame";
import { Info, Lamp, RoleSelect, Saved, Taken } from "../components/parts";
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogTitle } from "../components/ui/alert-dialog";
import { Button } from "../components/ui/button";
import { Card, CardHeader, CardTitle } from "../components/ui/card";
import { Combobox, ComboboxContent, ComboboxEmpty, ComboboxInput, ComboboxItem, ComboboxList } from "../components/ui/combobox";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLink, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { Meter } from "../components/ui/meter";
import { Select, SelectContent, SelectItem, SelectTrigger } from "../components/ui/select";
import { Skeleton } from "../components/ui/skeleton";
import { Switch } from "../components/ui/switch";
import { toast } from "../components/ui/toast";
import { Tooltip } from "../components/ui/tooltip";
import { type Budget, type Instance, type Job, type Member, type Person, send, useInstance, useSave } from "../lib/api";
import { ago, clock, period, provider, resetDay } from "../lib/format";

type Props = { i: Instance; reload: () => Promise<void> };

const api = (i: Instance, change: string) => `/admin/api/instances/${i.id}/${change}`;
const link = "text-link underline decoration-1 underline-offset-3 hover:decoration-2";

export function InstancePage({ id }: { id: string }) {
	const { data, lost, reload } = useInstance(id);
	React.useEffect(() => {
		if (data) document.title = `${data.name} – AgentRuntime`;
	}, [data]);
	useJobNews(data);

	return (
		<Frame section="Instances" me={data?.me}>
			{lost && (
				<div role="alert" className="mb-5 flex flex-wrap items-center gap-3 rounded-xl bg-card px-4 py-2 text-destructive">
					<CircleAlertIcon className="size-5 shrink-0" />
					<span className="flex-1">The server does not answer.{data && " What you see may be old."}</span>
					<Button variant="secondary" onClick={reload}>
						<RefreshCwIcon />
						Try again
					</Button>
				</div>
			)}
			{data ? <Loaded i={data} reload={reload} /> : !lost && <Loading />}
		</Frame>
	);
}

/** Says how an action ended that was running while this page was open. */
function useJobNews(i?: Instance) {
	const running = React.useRef(new Set<number>());
	React.useEffect(() => {
		for (const j of i?.jobs ?? []) {
			if (j.state === "waiting" || j.state === "running") running.current.add(j.id);
			else if (running.current.delete(j.id)) (j.state === "done" ? toast.done : toast.failed)(j.message);
		}
	}, [i]);
}

function Loading() {
	return (
		<div role="status" aria-label="Loading">
			<Skeleton className="h-4 w-24" />
			<Skeleton className="mt-4 h-9 w-72 max-w-full" />
			<Skeleton className="mt-4 h-5 w-48" />
			<div className="mt-9 grid gap-6 lg:grid-cols-[minmax(0,1fr)_25rem]">
				<Skeleton className="h-112 rounded-2xl" />
				<Skeleton className="h-64 rounded-2xl" />
			</div>
		</div>
	);
}

function Loaded({ i, reload }: Props) {
	const [deleting, setDeleting] = React.useState(false);
	return (
		<>
			<div className="flex flex-wrap items-start gap-x-6 gap-y-4">
				<div className="min-w-0 flex-1 basis-80">
					<a href="/admin/instances" className="inline-flex items-center gap-1.5 text-link text-sm hover:underline">
						<ArrowLeftIcon className="size-4" />
						Instances
					</a>
					<Name i={i} reload={reload} />
					<div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1">
						<Lamp kind={i.lamp}>{i.word}</Lamp>
						<span className="text-muted-foreground">{i.address}</span>
					</div>
				</div>
				<Actions i={i} reload={reload} />
			</div>

			{i.failed.map((j) => (
				<div key={j.id} role="alert" className="mt-5 flex gap-3 rounded-xl bg-card p-4">
					<CircleAlertIcon className="mt-0.5 size-5 shrink-0 text-destructive" />
					<p>
						<b className="font-semibold">
							{words[j.action]?.[1] ?? j.action} failed, {ago(j.at)}.
						</b>{" "}
						{j.message}
					</p>
				</div>
			))}

			<div className="mt-8 grid items-start gap-3 sm:gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,25rem)] lg:grid-rows-[auto_1fr]">
				<Members i={i} reload={reload} />
				<div className="grid gap-3 sm:gap-6 lg:row-span-2">
					<Health i={i} />
					<Key i={i} reload={reload} />
				</div>
				{i.jobs.length > 0 && <Jobs jobs={i.jobs} />}
			</div>

			<div className="mt-14 flex flex-wrap items-center gap-x-3">
				<Button variant="destructive-ghost" className="-ml-4" onClick={() => setDeleting(true)}>
					<Trash2Icon />
					Delete instance
				</Button>
				<span className="text-muted-foreground text-sm">Files and backups stay on the server.</span>
			</div>
			<Ask
				open={deleting}
				onClose={() => setDeleting(false)}
				title={`Delete ${i.name}?`}
				text="Running programs and agents stop, and its members can't open it any more. Files and backups stay on the server."
				yes="Delete"
				variant="destructive"
				act={async (form) => {
					const outcome = await send(api(i, "delete"), { confirm: String(form.get("confirm")) });
					if (outcome.done) location.reload(); // the server's page says how it goes on
					return outcome;
				}}
			>
				<label className="grid gap-1.5">
					<span>
						Type <b className="font-semibold">{i.id}</b>
					</span>
					<input name="confirm" autoComplete="off" autoCapitalize="none" className="h-9.5 rounded-lg border border-input px-3" />
				</label>
			</Ask>
		</>
	);
}

/** The name, which turns into a field. Enter or leaving it saves, Escape brings the old name back. */
function Name({ i, reload }: Props) {
	const [draft, setDraft] = React.useState("");
	const [open, setOpen] = React.useState(false);
	const live = React.useRef(false); // a field that goes away is left too, which must not save
	const pencil = React.useRef<HTMLButtonElement>(null);
	const { shown, sign, setSign, save } = useSave(i.name, (name) => send(api(i, "rename"), { name }), reload);
	const start = () => {
		live.current = true;
		setDraft(i.name);
		setOpen(true);
	};
	const end = () => {
		live.current = false;
		setOpen(false);
		requestAnimationFrame(() => pencil.current?.focus());
	};
	const submit = async () => {
		if (!live.current || sign?.kind === "saving") return;
		if (draft.trim() === i.name) {
			setSign(undefined);
			end();
		} else if ((await save(draft)).done) end();
	};
	const heading = "font-heading font-semibold text-[1.75rem] leading-tight tracking-tight sm:text-4xl";
	return (
		<div className="mt-1.5">
			{open ? (
				<input
					aria-label="Name of the instance"
					aria-invalid={sign?.kind === "failed"}
					autoFocus
					onFocus={(e) => e.target.select()}
					maxLength={80}
					value={draft}
					onChange={(e) => setDraft(e.target.value)}
					onBlur={submit}
					onKeyDown={(e) => {
						if (e.key === "Enter") submit();
						if (e.key === "Escape") {
							setSign(undefined);
							end();
						}
					}}
					className={`${heading} -mx-2 w-full rounded-lg bg-card px-2`}
				/>
			) : (
				<h1 className={heading}>
					{shown}
					<Tooltip text="Rename">
						<Button ref={pencil} variant="ghost" size="icon-sm" aria-label="Rename" className="ml-2 align-middle" onClick={start}>
							<PencilIcon />
						</Button>
					</Tooltip>
				</h1>
			)}
			<Saved sign={sign} />
		</div>
	);
}

function Actions({ i, reload }: Props) {
	const [open, setOpen] = React.useState<"" | "stop" | "backup" | "restore">("");
	const keep = useSave(i.keepRunning, (on) => send(api(i, "keep-running"), { on: on ? "on" : "off" }), reload);
	const start = (action: string) => async () => {
		const outcome = await send(api(i, action));
		await reload();
		return outcome;
	};
	const close = () => setOpen("");
	const command = `docker exec -it agentruntime-edge agentruntime instance restore ${i.id} <file>`;
	return (
		<div className="flex flex-wrap items-center gap-2.5 max-sm:w-full">
			{/* The switches. The next one goes here. */}
			<div className="flex flex-wrap items-center gap-2 max-sm:order-last max-sm:w-full">
				<label className="flex cursor-pointer items-center gap-2.5 font-semibold">
					<Switch checked={keep.shown} onCheckedChange={(on) => keep.save(on)} />
					Keep running
				</label>
				<Info about="keep running">
					On: it also runs when nobody uses it, starts again after a crash, and always takes one of the places for running instances. Off: it stops after {i.idle}{" "}
					without use.
				</Info>
				<Saved sign={keep.sign} className="sm:order-first" />
			</div>
			<Button variant="outline" className="max-sm:flex-1" disabled={i.busy} onClick={() => setOpen("backup")}>
				<HardDriveDownloadIcon />
				Back up
			</Button>
			{i.state !== "stopped" && (
				<Button variant="warn" className="max-sm:flex-1" disabled={i.busy} onClick={() => setOpen("stop")}>
					<SquareIcon className="fill-current" />
					Stop
				</Button>
			)}
			<DropdownMenu>
				<DropdownMenuTrigger render={<Button variant="outline" size="icon" aria-label="More" />}>
					<EllipsisIcon />
				</DropdownMenuTrigger>
				<DropdownMenuContent>
					<DropdownMenuItem onClick={() => copy(`https://${i.address}`)}>
						<CopyIcon />
						Copy address
					</DropdownMenuItem>
					<DropdownMenuItem onClick={() => setOpen("restore")}>
						<HistoryIcon />
						Restore a backup
					</DropdownMenuItem>
					<DropdownMenuLink href={`/admin/audit?instance=${i.id}`}>
						<ScrollTextIcon />
						Audit log
					</DropdownMenuLink>
				</DropdownMenuContent>
			</DropdownMenu>
			<Ask
				open={open === "stop"}
				onClose={close}
				title={`Stop ${i.name}?`}
				text={`Running programs and agents stop. Files and chats stay.${i.keepRunning ? " It starts again by itself, because keep running is on." : ""}`}
				yes="Stop"
				variant="warn"
				act={start("stop")}
			/>
			<Ask
				open={open === "backup"}
				onClose={close}
				title={`Back up ${i.name}?`}
				text={i.state === "stopped" ? "The backup stays on this server until you copy it away." : "Running programs and agents stop. It starts again after the backup."}
				yes="Back up"
				act={start("backup")}
			/>
			<AlertDialog open={open === "restore"} onOpenChange={(o) => o || close()}>
				<AlertDialogContent>
					<AlertDialogTitle>Restore a backup</AlertDialogTitle>
					<AlertDialogDescription>Run this on the server, with the backup's file name. It replaces what is in the instance now.</AlertDialogDescription>
					<code className="rounded-lg bg-secondary p-3 text-sm">{command}</code>
					<AlertDialogFooter>
						<AlertDialogCancel>Close</AlertDialogCancel>
						<Button onClick={() => copy(command)}>
							<CopyIcon />
							Copy
						</Button>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>
		</div>
	);
}

const copy = (text: string) =>
	navigator.clipboard.writeText(text).then(
		() => toast.done("Copied."),
		() => toast.failed("The browser did not allow copying."),
	);

function Members({ i, reload }: Props) {
	const [who, setWho] = React.useState<Member>(); // stays while the dialog closes, so its words do too
	const [leaving, setLeaving] = React.useState(false);
	return (
		<Card aria-labelledby="members">
			<CardHeader>
				<CardTitle id="members">
					Members <span className="ml-1 text-muted-foreground">{i.members.length}</span>
				</CardTitle>
				<Info about="members" className="ml-auto">
					Members share all files, chats and agents in it. An Admin can also change its settings.
				</Info>
			</CardHeader>
			{i.members.length === 0 ? (
				<p className="py-4 text-muted-foreground">No members yet. Nobody can open it until you add someone.</p>
			) : (
				<table className="w-full max-sm:block">
					<thead className="text-left text-muted-foreground text-sm max-sm:sr-only">
						<tr>
							<th className="w-1/2 pb-2 font-normal">Name</th>
							<th className="pb-2 font-normal">Role</th>
							<th>
								<span className="sr-only">Remove</span>
							</th>
						</tr>
					</thead>
					<tbody className="max-sm:block">
						{i.members.map((m) => (
							<MemberRow
								key={m.name}
								i={i}
								m={m}
								reload={reload}
								remove={() => {
									setWho(m);
									setLeaving(true);
								}}
							/>
						))}
					</tbody>
				</table>
			)}
			<Add i={i} reload={reload} />
			{who && (
				<Ask
					open={leaving}
					onClose={() => setLeaving(false)}
					title={`Remove ${who.display}?`}
					warnings={who.warnings}
					text="They can't open it any more. If it runs, it restarts, and running agents stop. All files and chats stay."
					yes="Remove"
					variant="destructive"
					act={async (form) => {
						const outcome = await send(api(i, `members/${who.name}/remove`), form.has("no-restart") ? { "no-restart": "1" } : {});
						await reload();
						if (outcome.done) toast.done(`${who.display} is removed.`);
						return outcome;
					}}
				>
					<label className="flex items-start gap-2.5">
						<input type="checkbox" name="no-restart" className="mt-1 size-4 accent-primary" />
						Don't restart. What they left running goes on.
					</label>
				</Ask>
			)}
		</Card>
	);
}

function MemberRow({ i, m, reload, remove }: Props & { m: Member; remove: () => void }) {
	const role = useSave(
		m.admin,
		(admin, confirmed) => send(api(i, "members"), { user: m.name, role: admin ? "admin" : "member", ...(confirmed && { confirm: "yes" }) }),
		reload,
	);
	return (
		<tr className="border-t max-sm:grid max-sm:grid-cols-[1fr_auto] max-sm:gap-y-2 max-sm:py-4 max-sm:first:border-t-0">
			<td className="py-2.5 pr-3 max-sm:p-0">
				<a href={`/admin/people/${m.name}`} className="font-semibold hover:underline">
					{m.display}
				</a>
				{m.disabled && (
					<span className="ml-2 inline-flex items-center gap-1 align-bottom text-muted-foreground text-sm">
						<UserXIcon className="size-4" />
						Disabled
					</span>
				)}
				{m.display !== m.name && <div className="text-muted-foreground text-sm">{m.name}</div>}
			</td>
			<td className="py-2.5 max-sm:order-last max-sm:col-span-2 max-sm:p-0">
				<div className="flex flex-wrap items-center gap-x-3 gap-y-1">
					<RoleSelect label={`Role of ${m.display}`} admin={role.shown} onChange={role.save} />
					<Saved sign={role.sign} />
				</div>
				<Ask
					open={!!role.ask}
					onClose={() => role.setAsk(undefined)}
					title={`Make ${m.display} a User?`}
					warnings={role.ask}
					text="Then nobody in it can change its settings, such as an own AI plan. The members can go on working."
					yes="Change role"
					variant="warn"
					act={() => role.save(false, true)}
				/>
			</td>
			<td className="text-right">
				<Tooltip text="Remove">
					<Button variant="ghost" size="icon" aria-label={`Remove ${m.display}`} onClick={remove}>
						<UserMinusIcon />
					</Button>
				</Tooltip>
			</td>
		</tr>
	);
}

function Add({ i, reload }: Props) {
	const [person, setPerson] = React.useState<Person | null>(null);
	const [admin, setAdmin] = React.useState(false);
	const [error, setError] = React.useState("");
	const [busy, setBusy] = React.useState(false);
	const input = React.useRef<HTMLInputElement>(null);
	if (i.others.length === 0) return null;

	const submit = async (e: React.SubmitEvent) => {
		e.preventDefault();
		if (busy) return;
		if (!person) {
			setError("Choose a person first.");
			input.current?.focus();
			return;
		}
		setBusy(true);
		const outcome = await send(api(i, "members"), { user: person.name, role: admin ? "admin" : "member" });
		await reload();
		setBusy(false);
		setError(outcome.error ?? "");
		if (!outcome.done) return;
		toast.done(`${person.display} is added.`);
		setPerson(null);
		setAdmin(false);
	};
	return (
		<form onSubmit={submit} className="mt-4 flex flex-wrap gap-2.5">
			<Combobox
				items={i.others}
				value={person}
				onValueChange={(p) => {
					setPerson(p);
					setError("");
				}}
				itemToStringLabel={(p: Person) => p.display}
				isItemEqualToValue={(a: Person, b: Person) => a.name === b.name}
				filter={(p: Person, q) => `${p.display} ${p.name}`.toLowerCase().includes(q.trim().toLowerCase())}
				autoHighlight
			>
				<ComboboxInput ref={input} placeholder="Add a person" aria-label="Add a person" className="flex-1 basis-full sm:basis-60" />
				<ComboboxContent>
					<ComboboxEmpty>
						Nobody found.{" "}
						<a href="/admin/new-person" className={link}>
							Create a person
						</a>
					</ComboboxEmpty>
					<ComboboxList>
						{(p: Person) => (
							<ComboboxItem key={p.name} value={p}>
								<span className="font-semibold">{p.display}</span>
								{p.display !== p.name && <span className="text-muted-foreground text-sm">{p.name}</span>}
								{p.disabled && <span className="ml-auto text-muted-foreground text-sm">Disabled</span>}
							</ComboboxItem>
						)}
					</ComboboxList>
				</ComboboxContent>
			</Combobox>
			<RoleSelect label="Role of the new member" admin={admin} onChange={setAdmin} className="max-sm:flex-1" />
			<Button type="submit" aria-disabled={busy}>
				<UserPlusIcon />
				Add
			</Button>
			{error && (
				<p role="alert" className="w-full text-destructive text-sm">
					{error}
				</p>
			)}
		</form>
	);
}

function Fact({ name, children }: { name: string; children: React.ReactNode }) {
	return (
		<div className="flex justify-between gap-4">
			<dt className="text-muted-foreground">{name}</dt>
			<dd className="text-right tabular-nums">{children}</dd>
		</div>
	);
}

function Health({ i }: { i: Instance }) {
	return (
		<Card aria-labelledby="health">
			<CardHeader>
				<CardTitle id="health">Health</CardTitle>
				<Info about="disk and memory" className="ml-auto">
					{i.diskMeasured ? `Disk measured ${ago(i.diskMeasured)}.` : "The disk is being measured."}
					{i.diskEnforced === "not enforced" &&
						" Its limit is not enforced: writing more works, but if the server's disk runs low, an instance over its limit is stopped."}
					{i.diskEnforced && i.diskEnforced !== "not enforced" && " Its limit is enforced: writing more fails."} To make room, its members delete files in it.
				</Info>
			</CardHeader>
			<div className="grid gap-4">
				{i.memory && <Taken name="Memory" of={i.memory} />}
				<Taken name="Disk" of={i.disk} />
				{i.tmp && <Taken name="Temporary files" of={i.tmp} />}
			</div>
			<dl className="mt-5 grid gap-2 text-sm empty:hidden">
				{i.state === "running" && !i.measured && <Fact name="Memory and answers">not known now</Fact>}
				{i.measured && <Fact name="Last answer">{i.answeredAt ? ago(i.answeredAt) : "none yet"}</Fact>}
				{i.startedAt && <Fact name="Running since">{clock(i.startedAt)}</Fact>}
			</dl>
			{i.outOfMemory && (
				<p className="mt-3 flex gap-2 text-sm text-warn">
					<TriangleAlertIcon className="size-4.5 shrink-0" />
					Memory ran out, {ago(i.outOfMemory)}
				</p>
			)}
		</Card>
	);
}

function Key({ i, reload }: Props) {
	const { shown, sign, save } = useSave(
		i.key,
		async (key) => {
			const outcome = await send(api(i, "key"), { key });
			if (outcome.done && outcome.done !== "Key assigned.") toast.done(outcome.done); // it says what to do now
			return outcome;
		},
		reload,
	);
	const keys = i.keys ?? [];
	const used = keys.find((k) => k.name === shown);
	const what = (k: { name: string; provider: string }) => (k.provider ? provider(k.provider) : k.name === "none" ? "Own plan" : "Not set");
	return (
		<Card aria-labelledby="key">
			<CardHeader>
				<CardTitle id="key">AI key</CardTitle>
				<Info about="the AI key" className="ml-auto">
					Pays for the AI in this instance. <b>default</b> is the company's shared key. With <b>none</b>, an Admin adds a plan of their own in Pi Roam, under Models →
					Add provider.
				</Info>
			</CardHeader>
			{i.keysDown ? (
				<p className="text-muted-foreground">The AI keys can't be read right now.</p>
			) : (
				<>
					<div className="flex flex-wrap items-center gap-x-3 gap-y-1">
						<Select value={shown} onValueChange={(v) => v && save(v)}>
							<SelectTrigger aria-label="AI key" className="w-64 max-w-full">
								<KeyRoundIcon className="text-muted-foreground" />
								<span className="truncate">{shown}</span>
							</SelectTrigger>
							<SelectContent>
								{keys.map((k) => (
									<SelectItem key={k.name} value={k.name}>
										<span>{k.name}</span>
										<span className="ml-auto pl-4 text-muted-foreground text-sm">{what(k)}</span>
									</SelectItem>
								))}
							</SelectContent>
						</Select>
						<Saved sign={sign} />
					</div>
					{used && <p className="mt-2 text-muted-foreground text-sm">{what(used)}</p>}
					{shown === i.key && i.budget && <Spent b={i.budget} />}
					{used && used.name !== "default" && used.name !== "none" && (
						<a href={`/admin/keys/${used.name}/replace`} className={`${link} mt-3 inline-block text-sm`}>
							Edit key
						</a>
					)}
				</>
			)}
		</Card>
	);
}

function Spent({ b }: { b: Budget }) {
	if (b.unknown) return <p className="mt-3">Budget not known now. The AI gateway did not answer.</p>;
	if (!b.limit) return <p className="mt-3">No budget. What it spent is not known.</p>;
	return (
		<div className="mt-3">
			<Meter aria-label="Budget" value={b.percent} getAriaValueText={() => `${b.spent} of ${b.limit}`} level={b.over ? "over" : b.word ? "near" : ""}>
				<div className="flex items-baseline gap-1.5">
					<b className="font-heading font-semibold text-2xl">{b.spent}</b> of {b.limit}
					{b.word && <span className={`ml-auto font-semibold text-sm ${b.over ? "text-destructive" : "text-warn"}`}>{b.word}</span>}
				</div>
			</Meter>
			<div className="mt-1.5 flex flex-wrap justify-between gap-x-4 text-muted-foreground text-sm">
				<span>{period(b.period)}</span>
				{b.resets && (
					<span>
						{b.expected ? "Starts again, expected on" : "Starts again"} {resetDay(b.resets)}
					</span>
				)}
			</div>
			{b.partial && <p className="mt-1.5 text-muted-foreground text-sm">Covers only some of its models.</p>}
		</div>
	);
}

// The action, and what it is called when it failed.
const words: Record<string, [string, string, React.ComponentType<{ className?: string }>]> = {
	backup: ["Back up", "The last backup", HardDriveDownloadIcon],
	stop: ["Stop", "The last stop", SquareIcon],
	restart: ["Restart", "The last restart", RefreshCwIcon],
	delete: ["Delete", "The last deletion", Trash2Icon],
};

const states = {
	done: ["Done", CheckIcon, "text-ok"],
	failed: ["Failed", CircleAlertIcon, "text-destructive"],
	waiting: ["Waiting", LoaderCircleIcon, "text-link [&_svg]:animate-spin"],
	running: ["Running", LoaderCircleIcon, "text-link [&_svg]:animate-spin"],
} as const;

function Jobs({ jobs }: { jobs: Job[] }) {
	return (
		<Card aria-labelledby="jobs">
			<CardHeader className="mb-2">
				<CardTitle id="jobs">Recent actions</CardTitle>
			</CardHeader>
			<ul>
				{jobs.map((j) => {
					const [name, , Icon] = words[j.action] ?? [j.action, "", HistoryIcon];
					const [word, Sign, look] = states[j.state];
					return (
						<li key={j.id} className="grid gap-x-4 gap-y-1 border-t py-3 first:border-t-0 sm:grid-cols-[8.5rem_1fr_auto]">
							<span className="flex items-center gap-2 self-start font-semibold">
								<Icon className={j.action === "stop" ? "size-4.5 fill-current" : "size-4.5"} />
								{name}
							</span>
							<span className="min-w-0">
								<span className={`inline-flex items-center gap-1.5 font-semibold ${look}`}>
									<Sign className="size-4.5" />
									{word}
								</span>
								{/* "Stopped." says no more than "Done". */}
								{j.message && j.message !== "Stopped." && <span className="block text-muted-foreground text-sm">{j.message}</span>}
							</span>
							<span className="text-muted-foreground text-sm sm:pt-0.5 sm:text-right">
								{j.by}, {ago(j.at)}
							</span>
						</li>
					);
				})}
			</ul>
		</Card>
	);
}
