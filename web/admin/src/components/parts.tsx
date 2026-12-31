import { CheckIcon, CircleAlertIcon, CircleHelpIcon, CircleIcon, InfoIcon, LoaderCircleIcon, ShieldIcon, TriangleAlertIcon, UserIcon } from "lucide-react";
import type * as React from "react";
import type { Amount, Instance, Sign } from "../lib/api";
import { cn } from "../lib/cn";
import { short } from "../lib/format";
import { Button } from "./ui/button";
import { Meter } from "./ui/meter";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./ui/select";

const lamps = {
	running: [CircleIcon, "text-ok [&_svg]:fill-current"],
	stopped: [CircleIcon, "text-muted-foreground"],
	unknown: [CircleHelpIcon, "text-muted-foreground"],
	busy: [LoaderCircleIcon, "text-link [&_svg]:animate-spin"],
	warn: [TriangleAlertIcon, "text-warn"],
	failed: [CircleAlertIcon, "text-destructive"],
} as const;

/** A state: a lamp and always a word. */
export function Lamp({ kind, children }: { kind: Instance["lamp"]; children: React.ReactNode }) {
	const [Icon, look] = lamps[kind];
	return (
		<span className={cn("inline-flex items-center gap-2 font-semibold [&_svg]:size-4.5", look)}>
			<Icon aria-hidden />
			<span className={kind === "running" ? "text-foreground" : undefined}>{children}</span>
		</span>
	);
}

/** Whether a control's value is saved, next to it. */
export function Saved({ sign, className }: { sign?: Sign; className?: string }) {
	const Icon = { saving: LoaderCircleIcon, saved: CheckIcon, failed: CircleAlertIcon }[sign?.kind ?? "saving"];
	return (
		<span
			role="status"
			className={cn(
				"flex items-center gap-1.5 text-sm",
				sign && { saving: "text-muted-foreground", saved: "font-semibold text-ok", failed: "text-destructive" }[sign.kind],
				className,
			)}
		>
			{sign && (
				<>
					<Icon aria-hidden className={cn("size-4 shrink-0", sign.kind === "saving" && "animate-spin")} />
					{sign.text}
				</>
			)}
		</span>
	);
}

/** What someone may want to know, behind an icon. */
export function Info({ about, children, className }: { about: string; children: React.ReactNode; className?: string }) {
	return (
		<Popover>
			<PopoverTrigger openOnHover delay={200} render={<Button variant="ghost" size="icon-sm" aria-label={`About ${about}`} className={className} />}>
				<InfoIcon />
			</PopoverTrigger>
			<PopoverContent>{children}</PopoverContent>
		</Popover>
	);
}

/** An amount of a limit. What is not known stays words. */
export function Taken({ name, of }: { name: string; of: Amount }) {
	const [text, limit] = short(of.text, of.limit);
	const line = (
		<div className="flex justify-between gap-4">
			<span>{name}</span>
			<span className="text-right tabular-nums">
				<b className={limit ? "font-semibold" : "font-normal"}>{text}</b>
				{limit && ` of ${limit}`}
			</span>
		</div>
	);
	if (!limit) return line;
	return (
		<Meter aria-label={name} value={of.percent} getAriaValueText={() => `${of.text} of ${of.limit}`} level={of.level}>
			{line}
		</Meter>
	);
}

const roles = [
	{ value: false, label: "User", icon: UserIcon },
	{ value: true, label: "Admin", icon: ShieldIcon },
];

export function RoleSelect({ label, admin, onChange, className }: { label: string; admin: boolean; onChange: (admin: boolean) => void; className?: string }) {
	return (
		<Select items={roles} value={admin} onValueChange={(v) => v !== null && onChange(v)}>
			<SelectTrigger aria-label={label} className={cn("w-35 whitespace-nowrap", className)}>
				{admin ? <ShieldIcon /> : <UserIcon />}
				<SelectValue />
			</SelectTrigger>
			<SelectContent>
				{roles.map(({ value, label, icon: Icon }) => (
					<SelectItem key={label} value={value}>
						<Icon className="text-muted-foreground" />
						{label}
					</SelectItem>
				))}
			</SelectContent>
		</Select>
	);
}
